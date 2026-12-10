package awsdriver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestS3RangeDiagnostics(t *testing.T) {
	d := s3ReadDiagnostic{awsBoundedBuffer: awsBoundedBuffer{limit: 4}}
	for _, chunk := range []string{"aws: [ERROR]: An error occurred (Inval", "idRange) when calling the GetObject", " operation"} {
		_, _ = d.Write([]byte(chunk))
	}
	if !d.invalidRange || d.data.String() != "aws:" {
		t.Fatalf("range diagnostic lost the status or exceeded its limit: %+v", d)
	}
	for _, value := range []string{"--range=bytes=2-5", "--range=bytes=8-"} {
		if !validS3RangeArg(value) {
			t.Fatalf("rejected valid range %q", value)
		}
	}
	for _, value := range []string{"--range=bytes=-1-6", "--range=bytes=8-2", "--range=bytes=0-4,7-9"} {
		if validS3RangeArg(value) {
			t.Fatalf("accepted invalid range %q", value)
		}
	}
}

func TestS3RangesOverHTTP(t *testing.T) {
	cli, err := exec.LookPath("aws")
	if err != nil {
		t.Skip("AWS CLI is needed for local HTTP transport integration")
	}
	dir := t.TempDir()
	bucket := filepath.Join(dir, "example-bucket")
	if err := os.Mkdir(bucket, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucket, "large.txt"), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	credentials := filepath.Join(dir, "credentials")
	if err := os.WriteFile(credentials, []byte("[default]\naws_access_key_id=local\naws_secret_access_key=local\n"), 0600); err != nil {
		t.Fatal(err)
	}
	observed := make(chan string, 20)
	files := http.FileServer(http.Dir(dir))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case observed <- r.Header.Get("Range"):
		default:
			t.Errorf("unexpected additional request %s %s", r.Method, r.URL)
		}
		if r.URL.Path != "/example-bucket/large.txt" {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("DATATREE_AWS", cli)
	t.Setenv("AWS_ENDPOINT_URL", server.URL)
	t.Setenv("AWS_ENDPOINT_URL_S3", server.URL)
	t.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "false")
	t.Setenv("HTTPS_PROXY", server.URL)
	t.Setenv("HTTP_PROXY", server.URL)
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentials)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	t.Setenv("DATATREE_AWS_MAX_OUTPUT_BYTES", "4")
	raw, err := encodeMountState(mountState{View: viewS3Object, Profile: "default", Region: "us-east-1", Operation: "s3-buckets", Identifier: "example-bucket", Key: "large.txt"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		offset, length int64
		expected       string
	}{{2, 4, "2345"}, {8, -1, "89"}, {50, 4, ""}, {-1, 4, ""}, {0, 0, ""}} {
		part, err := readAWSChild("s3-bytes:test", raw, test.offset, test.length)
		switch {
		case err != nil || string(part) != test.expected:
			t.Fatalf("S3 range offset=%d length=%d: expected %q, got %q: %v", test.offset, test.length, test.expected, part, err)
		default:
		}
	}
	if got := len(observed); got != 3 {
		t.Fatalf("expected three HTTP range requests, got %d", got)
	}
	var ranges []string
	for len(observed) > 0 {
		ranges = append(ranges, <-observed)
	}
	if strings.Join(ranges, ",") != "bytes=2-5,bytes=8-,bytes=50-53" {
		t.Fatalf("unexpected HTTP ranges: %q", ranges)
	}
	t.Setenv("DATATREE_AWS_MAX_OUTPUT_BYTES", "8192")
	for _, test := range []struct {
		path   string
		member string
	}{{"large.txt", ""}, {"large.txt/links", "links"}} {
		target, remaining, err := ResolveS3URL("s3://example-bucket/" + test.path + "?profile=default&region=us-east-1")
		if err != nil || !strings.HasPrefix(target.Name, "s3://example-bucket/large.txt?") || strings.Join(remaining, "/") != test.member {
			t.Fatalf("resolve %q: got %q, remaining %q, error %v", test.path, target.Name, remaining, err)
		}
	}
}
