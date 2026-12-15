package main

import (
	"encoding/json"
	"net/http"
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Resource  Resource `json:"resource"`
		Remaining []string `json:"remaining,omitempty"`
	}{resource, remaining})
}
