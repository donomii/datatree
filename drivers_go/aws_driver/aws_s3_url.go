package awsdriver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"datahumper/drivers_go/driverlib"
)

const s3TargetKey = "\x00datatree:root:s3"

const viewS3URL = "s3-url"

func parseS3URL(rawURL string) (mountState, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return mountState{}, fmt.Errorf("invalid S3 URL %q: %w", rawURL, err)
	}
	if target.Scheme != "s3" || !validS3Bucket(target.Host) {
		return mountState{}, fmt.Errorf("expected an s3:// URL with a bucket, got %q", rawURL)
	}
	if _, hasPassword := target.User.Password(); hasPassword {
		return mountState{}, fmt.Errorf("an S3 URL may specify a profile name, but must not contain a password")
	}
	query, err := url.ParseQuery(target.RawQuery)
	if err != nil {
		return mountState{}, fmt.Errorf("invalid query in S3 URL %q: %w", rawURL, err)
	}
	profile := query.Get("profile")
	if profile == "" {
		profile = target.User.Username()
	}
	state := mountState{View: viewS3URL, Operation: "s3-buckets", Identifier: target.Host,
		Key: strings.TrimPrefix(target.Path, "/"), Profile: profile, Region: query.Get("region")}
	return state, validateS3State(state)
}

func isS3Folder(state mountState) bool {
	return state.Key == "" || strings.HasSuffix(state.Key, "/")
}

func S3URLResource(rawURL string) (driverlib.Resource, error) {
	state, err := parseS3URL(rawURL)
	if err != nil {
		return driverlib.Resource{}, err
	} else if isS3Folder(state) {
		return driverlib.Resource{Name: rawURL, Key: s3TargetKey, Kind: "aws"}, nil
	} else {
		return driverlib.Resource{Name: rawURL, Key: s3TargetKey, Kind: driverlib.KindForName(state.Key), Readable: true, Size: -1}, nil
	}
}

// A slashless target can name an object, a prefix, or a member inside a byte filter.
func ResolveS3URL(rawURL string) (driverlib.Resource, []string, error) {
	target, err := parseS3URL(rawURL)
	if err != nil {
		return driverlib.Resource{}, nil, err
	}
	config, err := resolveAWSConfig()
	if err != nil {
		return driverlib.Resource{}, nil, err
	}
	reader, err := newS3URLReader(config, target.Profile)
	if err != nil {
		return driverlib.Resource{}, nil, err
	}
	if target.Key == "" {
		resource, _, err := reader.probe(target, "")
		return resource, nil, err
	}
	key := strings.TrimSuffix(target.Key, "/")
	var failures []error
	if !isS3Folder(target) {
		resource, _, err := reader.probe(target, key)
		if err == nil {
			return resource, nil, nil
		}
		failures = append(failures, err)
	}
	folder, found, folderErr := reader.probe(target, key+"/")
	if folderErr == nil && found {
		return folder, nil, nil
	}
	failures = append(failures, folderErr)
	if isS3Folder(target) && key != "" && !strings.HasSuffix(key, "/") {
		if resource, _, err := reader.probe(target, key); err == nil {
			return resource, nil, nil
		}
	}
	for ancestor := key; strings.Contains(ancestor, "/"); {
		ancestor = ancestor[:strings.LastIndex(ancestor, "/")]
		if ancestor == "" || strings.HasSuffix(ancestor, "/") {
			continue
		}
		if resource, _, err := reader.probe(target, ancestor); err == nil {
			return resource, strings.Split(key[len(ancestor)+1:], "/"), nil
		}
	}
	if folderErr == nil && isS3Folder(target) {
		return folder, nil, nil
	}
	return driverlib.Resource{}, nil, fmt.Errorf("cannot open %s: no matching S3 object, prefix, or object member: %w", rawURL, errors.Join(failures...))
}

func (reader *s3URLReader) probe(target mountState, key string) (driverlib.Resource, bool, error) {
	if !validS3Key(key) {
		return driverlib.Resource{}, false, fmt.Errorf("invalid S3 key or prefix %q", key)
	}
	target.Key = key
	resolved, data, err := reader.read(target, 0, 0, true)
	if err != nil {
		return driverlib.Resource{}, false, err
	}
	location := url.URL{Scheme: "s3", Host: resolved.Identifier, Path: "/" + key}
	query := url.Values{"region": {resolved.Region}, "profile": {resolved.Profile}}
	location.RawQuery = query.Encode()
	resource, err := S3URLResource(location.String())
	if err != nil {
		return driverlib.Resource{}, false, err
	}
	if isS3Folder(resolved) {
		var page struct {
			Contents       []json.RawMessage
			CommonPrefixes []json.RawMessage
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return driverlib.Resource{}, false, fmt.Errorf("invalid S3 prefix listing for %q: %w", key, err)
		}
		return resource, len(page.Contents) > 0 || len(page.CommonPrefixes) > 0, nil
	}
	var metadata struct{ ContentLength *int64 }
	if err := json.Unmarshal(data, &metadata); err != nil || metadata.ContentLength == nil || *metadata.ContentLength < 0 {
		return driverlib.Resource{}, false, fmt.Errorf("invalid S3 object metadata for %q: expected nonnegative ContentLength, got %s", key, data)
	}
	resource.Size = *metadata.ContentLength
	return resource, true, nil
}

func ReadS3URL(rawURL string, offset, length int64) ([]byte, error) {
	state, err := parseS3URL(rawURL)
	if err != nil {
		return nil, err
	} else if offset < 0 || length == 0 {
		return nil, nil
	} else if isS3Folder(state) {
		raw, err := encodeMountState(state)
		return driverlib.SliceRange(raw, offset, length), err
	}
	config, err := resolveAWSConfig()
	if err != nil {
		return nil, err
	}
	reader, err := newS3URLReader(config, state.Profile)
	if err != nil {
		return nil, err
	}
	_, data, err := reader.read(state, offset, length, false)
	return data, err
}

func listS3URL(config awsConfig, state mountState) ([]driverlib.Resource, map[string][]byte, error) {
	if !isS3Folder(state) {
		return nil, nil, fmt.Errorf("cannot list S3 object %q in bucket %q as a folder", state.Key, state.Identifier)
	}
	reader, err := newS3URLReader(config, state.Profile)
	if err != nil {
		return nil, nil, err
	}
	resolved, listing, err := reader.read(state, 0, -1, false)
	if err != nil {
		return nil, nil, err
	}
	return s3ListingResources(resolved, listing)
}

func s3URLProfiles(config awsConfig, profile string) ([]string, error) {
	if profile != "" {
		return []string{profile}, nil
	}
	profiles, _, err := configuredProfiles(config)
	if err != nil {
		return nil, err
	} else if len(profiles) == 0 {
		return nil, fmt.Errorf("AWS CLI has no configured profiles to open the S3 URL")
	}
	return orderS3Profiles(profiles), nil
}

func orderS3Profiles(profiles []string) []string {
	for _, preferred := range []string{os.Getenv("AWS_PROFILE"), os.Getenv("AWS_DEFAULT_PROFILE"), "default"} {
		if index := slices.Index(profiles, preferred); index >= 0 {
			copy(profiles[1:index+1], profiles[:index])
			profiles[0] = preferred
			break
		}
	}
	return profiles
}

type s3URLReader struct {
	config   awsConfig
	profiles []string
	regions  map[string]string
	renewed  bool
}

func newS3URLReader(config awsConfig, profile string) (*s3URLReader, error) {
	profiles, err := s3URLProfiles(config, profile)
	if err != nil {
		return nil, err
	}
	return &s3URLReader{config: config, profiles: profiles, regions: make(map[string]string)}, nil
}

func (reader *s3URLReader) read(target mountState, offset, length int64, probe bool) (mountState, []byte, error) {
	config := reader.config
	var failures []error
	var renew func() (mountState, []byte, error)
	for _, profile := range reader.profiles {
		if !validProfile(profile) {
			failures = append(failures, fmt.Errorf("cannot use AWS profile %q because its name is unsupported", profile))
			continue
		}
		state := target
		state.Profile = profile
		if state.Region == "" {
			state.Region = reader.regions[profile]
			if state.Region == "" {
				region, err := configuredRegion(config, profile)
				if err != nil {
					failures = append(failures, err)
					continue
				}
				state.Region, reader.regions[profile] = region, region
			}
		}
		var args []string
		var read func() ([]byte, error)
		if isS3Folder(state) {
			state.View = viewS3Objects
			args = s3ListArgs(state)
			if probe {
				args = awsRemoteArgs([]string{"s3api", "list-objects-v2", "--bucket", state.Identifier, "--delimiter", "/", "--prefix=" + state.Key, "--max-keys=1", "--no-paginate"}, state.Profile, state.Region)
			}
			read = func() ([]byte, error) { return runAWSCommand(config, args, "listing the S3 prefix", false) }
		} else if probe {
			args = awsRemoteArgs([]string{"s3api", "head-object", "--bucket", state.Identifier, "--key=" + state.Key}, state.Profile, state.Region)
			read = func() ([]byte, error) { return runAWSCommand(config, args, "locating the S3 object", false) }
		} else {
			state.View = viewS3Object
			args = s3ReadArgs(state)
			read = func() ([]byte, error) { return readS3Range(config, state, offset, length) }
		}
		assertReadOnlyAWSInvocation(args)
		data, err := read()
		if err == nil {
			return state, data, nil
		}
		if !reader.renewed && renew == nil && canRenewAWSLogin(config, args, err) {
			expired := err
			renew = func() (mountState, []byte, error) {
				data, err := renewAWSLogin(config, args, read, expired)
				return state, data, err
			}
		}
		failures = append(failures, fmt.Errorf("profile %q region %q: %w", profile, state.Region, err))
	}
	if renew != nil {
		reader.renewed = true
		state, data, err := renew()
		if err == nil {
			return state, data, nil
		}
		failures = append(failures, err)
	}
	return mountState{}, nil, fmt.Errorf("cannot open s3://%s/%s: %w", target.Identifier, target.Key, errors.Join(failures...))
}
