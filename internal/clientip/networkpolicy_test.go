package clientip

import (
	"os"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestNetworkPolicyPeers(t *testing.T) {
	data, err := os.ReadFile("../../deploy/kubernetes/networkpolicy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type selector struct {
		Labels map[string]string `yaml:"matchLabels"`
	}
	var policy struct {
		Spec struct {
			Ingress []struct {
				From []struct {
					Namespace *selector `yaml:"namespaceSelector"`
					Pod       selector  `yaml:"podSelector"`
				}
			}
		}
	}
	if err := yaml.Unmarshal(data, &policy); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"monitoring": "prometheus", "ingress-nginx": "ingress-nginx"}
	for _, rule := range policy.Spec.Ingress {
		for _, peer := range rule.From {
			labels := peer.Pod.Labels
			app := labels["app.kubernetes.io/name"]
			if peer.Namespace == nil {
				if app != "gos3" {
					t.Errorf("unexpected local peer %v", labels)
				}
				continue
			}
			ns := peer.Namespace.Labels["kubernetes.io/metadata.name"]
			if app == "" || app != want[ns] {
				t.Errorf("unexpected peer for %q: %v", ns, labels)
			}
			if ns == "ingress-nginx" && labels["app.kubernetes.io/component"] != "controller" {
				t.Error("missing controller selector")
			}
			delete(want, ns)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing peers %v", want)
	}
}
