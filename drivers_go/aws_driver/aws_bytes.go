package awsdriver

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"

	"datahumper/drivers_go/driverlib"
)

// Only the provider sees descriptors. Every consuming filter gets file bytes.
func readAWSChild(key string, value []byte, offset int64, length int64) ([]byte, error) {
	switch {
	case !strings.HasPrefix(key, "s3-bytes:"):
		return driverlib.SliceRange(value, offset, length), nil
	default:
	}
	state, err := parseMountState(value)
	switch {
	case err != nil:
		return nil, err
	case state.View != viewS3Object:
		return nil, fmt.Errorf("invalid S3 byte child: expected object descriptor, got %q", state.View)
	default:
	}
	if offset < 0 || length == 0 {
		return nil, nil
	}
	config, err := resolveAWSConfig()
	switch {
	case err != nil:
		return nil, err
	default:
	}
	// The CLI metadata limit is not a file-size limit. Local and remote files
	// use the same whole-document contract for filters such as ZIP and JSON.
	// Finite ranges use S3 GetObject so previews transfer only the requested bytes.
	args := s3ReadArgs(state)
	assertReadOnlyAWSInvocation(args)
	return withAWSLogin(config, args, func() ([]byte, error) {
		return readS3Range(config, state, offset, length)
	})
}

func s3RangeArgs(state mountState, offset, length int64, destination string) []string {
	if offset < 0 || length == 0 {
		return nil
	}
	byteRange := fmt.Sprintf("bytes=%d-", offset)
	if length > 0 {
		byteRange += fmt.Sprint(offset + min(length-1, math.MaxInt64-offset))
	}
	return awsRemoteArgs([]string{"s3api", "get-object", "--bucket", state.Identifier, "--key=" + state.Key, "--range=" + byteRange, destination}, state.Profile, state.Region)
}

func readS3Range(config awsConfig, state mountState, offset int64, length int64) ([]byte, error) {
	if offset < 0 || length == 0 {
		return nil, nil
	}
	args := s3ReadArgs(state)
	var output bytes.Buffer
	var destination io.Writer = &output
	var tempPath string
	if offset != 0 || length > 0 {
		file, err := os.CreateTemp("", "datatree-s3-range-*")
		if err != nil {
			return nil, fmt.Errorf("cannot create temporary S3 range file: %w", err)
		}
		tempPath = file.Name()
		defer os.Remove(tempPath)
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("cannot close S3 range file %q: %w", tempPath, err)
		}
		args = s3RangeArgs(state, offset, length, tempPath)
		destination = io.Discard // GetObject writes the object to its output file and metadata to stdout.
	}
	assertReadOnlyAWSInvocation(args)
	stderr := s3ReadDiagnostic{awsBoundedBuffer: awsBoundedBuffer{limit: config.maxOutputBytes}}
	command := exec.Command(config.executable, args...)
	command.Stdout, command.Stderr = destination, &stderr
	if err := command.Run(); err != nil || stderr.exceeded() {
		message := stderr.data.String()
		if err != nil && tempPath != "" && stderr.invalidRange {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot read S3 object %q from bucket %q at offset %d length %d: %v with %d stderr bytes (limit %d): %s", state.Key, state.Identifier, offset, length, err, stderr.total, config.maxOutputBytes, message)
	}
	if tempPath != "" {
		info, err := os.Stat(tempPath)
		if err != nil {
			return nil, err
		}
		if length >= 0 && info.Size() > length {
			return nil, fmt.Errorf("S3 returned %d bytes for object %q in bucket %q at offset %d, requested at most %d", info.Size(), state.Key, state.Identifier, offset, length)
		}
		return os.ReadFile(tempPath)
	}
	return output.Bytes(), nil
}

type s3ReadDiagnostic struct {
	awsBoundedBuffer
	suffix       string
	invalidRange bool
}

func (d *s3ReadDiagnostic) Write(data []byte) (int, error) {
	const invalidRange = "An error occurred (InvalidRange) when calling the GetObject operation"
	const unsatisfiable = "An error occurred (416) when calling the GetObject operation"
	if !d.invalidRange {
		text := d.suffix + string(data)
		d.invalidRange = strings.Contains(text, invalidRange) || strings.Contains(text, unsatisfiable)
		d.suffix = text[max(0, len(text)-len(invalidRange)+1):]
	}
	return d.awsBoundedBuffer.Write(data)
}
