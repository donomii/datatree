package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	awsdriver "datahumper/drivers_go/aws_driver"
	"datahumper/drivers_go/driverlib"
)

func isS3URL(target string) bool {
	return strings.HasPrefix(strings.ToLower(target), "s3://")
}

func (s *Store) openS3Resource(rawURL string) (Resource, []string, error) {
	target, remaining, err := awsdriver.ResolveS3URL(rawURL)
	if err != nil {
		return Resource{}, nil, err
	}
	return s.s3ResourceHandle(target), remaining, nil
}

func s3TreePath(location string) ([]string, error) {
	target, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	profile, region := target.Query().Get("profile"), target.Query().Get("region")
	if profile == "" || region == "" || target.Host == "" {
		return nil, fmt.Errorf("expected a resolved S3 bucket, profile and region in %q", location)
	}
	path := []string{"aws", profile, "[regions and resources]", region, "[service catalog]", "S3 buckets", target.Host}
	for _, part := range strings.SplitAfter(strings.TrimPrefix(target.Path, "/"), "/") {
		if part != "" {
			path = append(path, part)
		}
	}
	return path, nil
}

func (s *Store) s3ResourceHandle(target driverlib.Resource) Resource {
	step := routeStep{Driver: "root_driver", Name: target.Name, Key: target.Key, Kind: target.Kind}
	handle := sealRoute(s.recoveryKey, handleRoute{Version: 1, Root: target.Name, Steps: []routeStep{step}})
	return Resource{Name: target.Name, Kind: target.Kind, Size: target.Size, Readable: target.Readable, Handle: handle}
}

func openS3URLResponse(store *Store, w http.ResponseWriter, rawURL string) {
	if _, err := awsdriver.S3URLResource(rawURL); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resource, remaining, err := store.openS3Resource(rawURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	path, err := s3TreePath(resource.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Resource  Resource `json:"resource"`
		Path      []string `json:"path"`
		Remaining []string `json:"remaining,omitempty"`
	}{resource, path, remaining})
}
