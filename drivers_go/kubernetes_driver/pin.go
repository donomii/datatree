package kubernetesdriver

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"datahumper/drivers_go/driverlib"
)

func parseKubernetesPin(rawURL string) (MountState, string, error) {
	scheme, path, found := strings.Cut(rawURL, "://")
	parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
	if !found || !strings.EqualFold(scheme, "k8s") || len(parts) > 4 || strings.ContainsAny(path, "?#") {
		return MountState{}, "", fmt.Errorf("invalid Kubernetes pin %q: expected k8s://context[/namespace-or-[cluster-scoped][/type[/object]]]", rawURL)
	}
	var names [4]string
	for index, part := range parts {
		name, err := url.PathUnescape(part)
		if err != nil {
			return MountState{}, "", fmt.Errorf("invalid Kubernetes pin %q at component %d: %w", rawURL, index+1, err)
		}
		if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n") {
			return MountState{}, "", fmt.Errorf("invalid Kubernetes pin %q: component %d must be a non-empty UTF-8 name on one line", rawURL, index+1)
		}
		if err := validateSelection(name, "pin component"); err != nil {
			return MountState{}, "", err
		}
		if index > 0 {
			if strings.Contains(name, "/") || (index == 2 && strings.Contains(name, ",")) {
				return MountState{}, "", fmt.Errorf("invalid Kubernetes pin %q: expected a single identifier at component %d, got %q", rawURL, index+1, name)
			}
			if err := safePositional(name, "Kubernetes pin component"); err != nil {
				return MountState{}, "", err
			}
		}
		names[index] = name
	}
	state := MountState{Context: names[0], Namespace: names[1], Type: names[2]}
	if state.Namespace == clusterScopedEntryName {
		state.Namespace, state.Cluster = "", true
	}
	return state, names[3], nil
}

func KubernetesPinResource(rawURL string) (driverlib.Resource, error) {
	state, object, err := parseKubernetesPin(rawURL)
	switch {
	case err != nil:
		return driverlib.Resource{}, err
	case object != "":
		return driverlib.Resource{Name: rawURL, Kind: kindForObjectType(state.Type), Size: -1, Readable: true}, nil
	default:
		return driverlib.Resource{Name: rawURL, Kind: "kubernetes"}, nil
	}
}

func ReadKubernetesPin(rawURL string, offset, length int64) ([]byte, error) {
	state, object, err := parseKubernetesPin(rawURL)
	if err != nil {
		return nil, err
	}
	var data []byte
	if object == "" {
		data, err = encodeMountState(state)
	} else {
		config, configErr := resolveKubernetesConfig()
		if configErr != nil {
			return nil, configErr
		}
		data, err = fetchObjectManifest(config, state, object)
	}
	return driverlib.SliceRange(data, offset, length), err
}
