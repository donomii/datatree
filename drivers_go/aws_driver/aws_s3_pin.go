package awsdriver

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"datahumper/drivers_go/driverlib"
)

const viewS3Pin = "s3-pin"

func parseS3Pin(rawURL string) (mountState, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return mountState{}, fmt.Errorf("invalid pinned S3 URL %q: %w", rawURL, err)
	}
	if target.Scheme != "s3" || !validS3Bucket(target.Host) {
		return mountState{}, fmt.Errorf("expected a pinned s3:// URL with a bucket, got %q", rawURL)
	}
	if _, hasPassword := target.User.Password(); hasPassword {
		return mountState{}, fmt.Errorf("a pinned S3 URL may specify a profile name, but must not contain a password")
	}
	query, err := url.ParseQuery(target.RawQuery)
	if err != nil {
		return mountState{}, fmt.Errorf("invalid query in pinned S3 URL %q: %w", rawURL, err)
	}
	profile := query.Get("profile")
	if profile == "" {
		profile = target.User.Username()
	}
	state := mountState{View: viewS3Pin, Operation: "s3-buckets", Identifier: target.Host,
		Key: strings.TrimPrefix(target.Path, "/"), Profile: profile, Region: query.Get("region")}
	return state, validateS3State(state)
}

func isS3Folder(state mountState) bool {
	return state.Key == "" || strings.HasSuffix(state.Key, "/")
}

func S3PinResource(rawURL string) (driverlib.Resource, error) {
	state, err := parseS3Pin(rawURL)
	if err != nil {
		return driverlib.Resource{}, err
	} else if isS3Folder(state) {
		return driverlib.Resource{Name: rawURL, Kind: "aws"}, nil
	} else {
		return driverlib.Resource{Name: rawURL, Kind: driverlib.KindForName(state.Key), Readable: true, Size: -1}, nil
	}
}

func ReadS3Pin(rawURL string, offset, length int64) ([]byte, error) {
	state, err := parseS3Pin(rawURL)
	if err != nil {
		return nil, err
	} else if isS3Folder(state) {
		raw, err := encodeMountState(state)
		return driverlib.SliceRange(raw, offset, length), err
	}
	config, err := resolveAWSConfig()
	if err != nil {
		return nil, err
	}
	_, data, err := readPinnedS3Target(config, state, offset, length)
	return data, err
}

func listS3Pin(config awsConfig, state mountState) ([]driverlib.Resource, map[string][]byte, error) {
	if !isS3Folder(state) {
		return nil, nil, fmt.Errorf("cannot list pinned S3 object %q in bucket %q as a folder", state.Key, state.Identifier)
	}
	resolved, listing, err := readPinnedS3Target(config, state, 0, -1)
	if err != nil {
		return nil, nil, err
	}
	return s3ListingResources(resolved, listing)
}

func s3PinProfiles(config awsConfig, profile string) ([]string, error) {
	if profile != "" {
		return []string{profile}, nil
	}
	profiles, _, err := configuredProfiles(config)
	if err != nil {
		return nil, err
	} else if len(profiles) == 0 {
		return nil, fmt.Errorf("AWS CLI has no configured profiles to open the pinned S3 URL")
	}
	for _, preferred := range []string{os.Getenv("AWS_PROFILE"), os.Getenv("AWS_DEFAULT_PROFILE"), "default"} {
		if index := slices.Index(profiles, preferred); index >= 0 {
			copy(profiles[1:index+1], profiles[:index])
			profiles[0] = preferred
			break
		}
	}
	return profiles, nil
}

func readPinnedS3Target(config awsConfig, pin mountState, offset, length int64) (mountState, []byte, error) {
	profiles, err := s3PinProfiles(config, pin.Profile)
	if err != nil {
		return mountState{}, nil, err
	}
	var failures []error
	for _, profile := range profiles {
		state := pin
		state.Profile = profile
		if state.Region == "" {
			state.Region, err = configuredRegion(config, profile)
			if err != nil {
				failures = append(failures, err)
				continue
			}
		}
		var args []string
		var read func() ([]byte, error)
		if isS3Folder(state) {
			state.View = viewS3Objects
			args = s3ListArgs(state)
			read = func() ([]byte, error) { return runAWSCommand(config, args, "listing the pinned S3 prefix", false) }
		} else {
			state.View = viewS3Object
			args = s3ReadArgs(state)
			read = func() ([]byte, error) { return readS3Range(config, state, offset, length) }
		}
		assertReadOnlyAWSInvocation(args)
		var data []byte
		if pin.Profile != "" {
			data, err = withAWSLogin(config, args, read)
		} else {
			data, err = read()
		}
		if err == nil {
			return state, data, nil
		}
		failures = append(failures, fmt.Errorf("profile %q region %q: %w", profile, state.Region, err))
	}
	return mountState{}, nil, fmt.Errorf("cannot open s3://%s/%s: %w", pin.Identifier, pin.Key, errors.Join(failures...))
}
