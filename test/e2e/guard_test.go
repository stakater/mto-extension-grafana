//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// e2eNodeLabel marks every node of a cluster made from kind-config.yaml. The
// suite installs into, and deletes from, no other cluster: E2E_KIND_CLUSTER
// may name a cluster made for something else.
const e2eNodeLabel = "mto-extension-grafana.stakater.com/e2e"

// errNotE2ECluster is the refusal of a cluster kind-config.yaml didn't make.
var errNotE2ECluster = errors.New("not a cluster made from test/e2e/kind-config.yaml")

// ownCluster returns nil only when there are nodes and every one carries
// e2eNodeLabel=true.
func ownCluster(nodes []corev1.Node) error {
	if len(nodes) == 0 {
		return fmt.Errorf("%w: it has no nodes", errNotE2ECluster)
	}
	for _, n := range nodes {
		if n.Labels[e2eNodeLabel] != "true" {
			return fmt.Errorf("%w: node %s has no label %s=true", errNotE2ECluster, n.Name, e2eNodeLabel)
		}
	}
	return nil
}

// TestOwnCluster runs without a cluster: make test-e2e-unit.
func TestOwnCluster(t *testing.T) {
	t.Parallel()
	node := func(name string, labels map[string]string) corev1.Node {
		return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
	}
	marked := map[string]string{e2eNodeLabel: "true"}
	tests := []struct {
		name   string
		nodes  []corev1.Node
		refuse bool
	}{
		{name: "refuses_a_cluster_without_nodes", nodes: nil, refuse: true},
		{name: "refuses_a_node_without_labels", nodes: []corev1.Node{node("a", nil)}, refuse: true},
		{name: "refuses_a_node_with_other_labels",
			nodes: []corev1.Node{node("a", map[string]string{"kubernetes.io/os": "linux"})}, refuse: true},
		{name: "refuses_the_operator_suites_label",
			nodes:  []corev1.Node{node("a", map[string]string{"grafana-config-operator.stakater.com/e2e": "true"})},
			refuse: true},
		{name: "refuses_the_label_set_to_false",
			nodes: []corev1.Node{node("a", map[string]string{e2eNodeLabel: "false"})}, refuse: true},
		{name: "refuses_the_label_set_to_empty",
			nodes: []corev1.Node{node("a", map[string]string{e2eNodeLabel: ""})}, refuse: true},
		{name: "refuses_one_unmarked_node_of_two", nodes: []corev1.Node{node("a", marked), node("b", nil)}, refuse: true},
		{name: "accepts_one_marked_node", nodes: []corev1.Node{node("a", marked)}},
		{name: "accepts_two_marked_nodes", nodes: []corev1.Node{node("a", marked), node("b", marked)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ownCluster(tc.nodes)
			if tc.refuse != errors.Is(err, errNotE2ECluster) {
				t.Fatalf("ownCluster() = %v, want a refusal: %t", err, tc.refuse)
			}
			if !tc.refuse && err != nil {
				t.Fatalf("ownCluster() = %v, want nil", err)
			}
		})
	}
}
