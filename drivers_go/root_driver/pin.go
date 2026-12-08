package rootdriver

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	awsdriver "datahumper/drivers_go/aws_driver"
	"datahumper/drivers_go/driverlib"
	kubernetesdriver "datahumper/drivers_go/kubernetes_driver"
	urldriver "datahumper/drivers_go/url_driver"
)

const PinnedEntryKey = "\x00datatree:virtual:pin"

type pinnedLocation struct {
	resource   driverlib.Resource
	filePath   string
	readRemote func(string, int64, int64) ([]byte, error)
}

func PinnedResource(rawURL string) (driverlib.Resource, error) {
	pin, err := parsePinnedLocation(rawURL)
	return pin.resource, err
}

func parsePinnedLocation(rawURL string) (pinnedLocation, error) {
	var pin pinnedLocation
	var err error
	scheme, _, _ := strings.Cut(rawURL, "://")
	switch strings.ToLower(scheme) {
	case "s3":
		pin.resource, err = awsdriver.S3PinResource(rawURL)
		pin.readRemote = awsdriver.ReadS3Pin
	case "k8s":
		pin.resource, err = kubernetesdriver.KubernetesPinResource(rawURL)
		pin.readRemote = kubernetesdriver.ReadKubernetesPin
	case "http", "https":
		_, err = urldriver.ValidateURL(rawURL)
		pin.resource = driverlib.Resource{Kind: "url", Size: int64(len(rawURL)), Readable: true}
	case "file":
		pin, err = pinnedFileLocation(rawURL)
	default:
		err = fmt.Errorf("expected an s3://, k8s://, file://, http:// or https:// URL")
	}
	if err != nil {
		return pinnedLocation{}, fmt.Errorf("cannot pin %q: %w", rawURL, err)
	}
	pin.resource.Name, pin.resource.Key = rawURL, PinnedEntryKey
	return pin, nil
}

func pinnedFileLocation(rawURL string) (pinnedLocation, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return pinnedLocation{}, err
	}
	if target.User != nil || (target.Host != "" && !strings.EqualFold(target.Host, "localhost")) || !filepath.IsAbs(target.Path) {
		return pinnedLocation{}, fmt.Errorf("expected a local file URL with an absolute path")
	}
	info, err := os.Stat(target.Path)
	if err != nil {
		return pinnedLocation{}, err
	}
	resource := driverlib.Resource{Kind: driverlib.KindForName(target.Path), Size: info.Size(), Readable: true}
	if info.IsDir() {
		resource = driverlib.Resource{Kind: "directory"}
		if driverlib.HasGitMarker(target.Path) {
			resource.Kind = "git"
		}
	} else if !info.Mode().IsRegular() {
		return pinnedLocation{}, fmt.Errorf("expected a file or directory at %q, got %s", target.Path, info.Mode())
	}
	return pinnedLocation{resource: resource, filePath: target.Path}, nil
}

func (pin pinnedLocation) serveRange(enc *json.Encoder, req driverlib.RangeReq) {
	switch {
	case pin.filePath != "":
		driverlib.ServeFileChild(enc, pin.filePath, req.Offset, req.Length)
	case pin.readRemote != nil:
		data, err := pin.readRemote(pin.resource.Name, req.Offset, req.Length)
		if err != nil {
			driverlib.SendRangeError(enc, err.Error())
		} else {
			driverlib.SendRange(enc, data)
		}
	default:
		driverlib.SendRange(enc, driverlib.SliceRange([]byte(pin.resource.Name), req.Offset, req.Length))
	}
}
