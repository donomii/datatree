package kubernetesdriver

import (
	"bytes"
	"testing"
)

func TestKubernetesPin(t *testing.T) {
	const prefix = "k8s://arn:aws:eks:us-east-1:123456789012:cluster%2Fprimary/"
	const namespace = "data"
	rawURL := prefix + namespace + "/pods/"
	resource, err := KubernetesPinResource(rawURL)
	if err != nil || resource.Name != rawURL || resource.Kind != "kubernetes" {
		t.Fatalf("pin resource for %q = %+v, %v", rawURL, resource, err)
	}
	data, err := ReadKubernetesPin(rawURL, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseMountState(data)
	want := MountState{Context: "arn:aws:eks:us-east-1:123456789012:cluster/primary", Namespace: namespace, Type: "pods"}
	if err != nil || got != want {
		t.Fatalf("pin mount = %+v, %v; want %+v", got, err, want)
	}
	part, err := ReadKubernetesPin(rawURL, 5, 7)
	if err != nil || !bytes.Equal(part, data[5:12]) {
		t.Fatalf("pin byte range = %q, %v; want %q", part, err, data[5:12])
	}
	objectURL := prefix + "%5Bcluster-scoped%5D/nodes/worker"
	state, object, err := parseKubernetesPin(objectURL)
	if err != nil || !state.Cluster || state.Namespace != "" || object != "worker" {
		t.Fatalf("cluster object pin = %+v, %q, %v", state, object, err)
	}
	resource, err = KubernetesPinResource(objectURL)
	if err != nil || resource.Name != objectURL || resource.Kind != "k8s-node" || !resource.Readable {
		t.Fatalf("object pin resource for %q = %+v, %v", objectURL, resource, err)
	}
	for _, invalid := range []string{"k8s://", prefix + "/pods", prefix + "data/%zz", prefix + "data/--help", prefix + "data/pods/n%2Fx", prefix + "data/pods/n/extra"} {
		if _, err := KubernetesPinResource(invalid); err == nil {
			t.Errorf("expected invalid pin %q to fail", invalid)
		}
	}
}
