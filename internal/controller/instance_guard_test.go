package controller

import (
	"testing"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func mkGrafanaCR(ns, name, serverNS, serverName string) extv1alpha1.Grafana {
	g := extv1alpha1.Grafana{}
	g.Namespace = ns
	g.Name = name
	g.Spec.Server.Namespace = serverNS
	g.Spec.Server.Name = serverName
	return g
}

func withCreation(g extv1alpha1.Grafana, epochSecs int64) extv1alpha1.Grafana {
	g.CreationTimestamp = metav1.Unix(epochSecs, 0)
	return g
}

func withDeletion(g extv1alpha1.Grafana, epochSecs int64) extv1alpha1.Grafana {
	t := metav1.Unix(epochSecs, 0)
	g.DeletionTimestamp = &t
	return g
}

func TestDesignatedInstanceOwner(t *testing.T) {
	t.Parallel()

	// self is the first element; the list always includes self (as List returns).
	tests := []struct {
		name      string
		all       []extv1alpha1.Grafana
		wantOwner string
		wantSelf  bool
	}{
		{
			name:      "sole_cr_owns_its_instance",
			all:       []extv1alpha1.Grafana{mkGrafanaCR("ns1", "a", "graf-ns", "graf")},
			wantOwner: "ns1/a",
			wantSelf:  true,
		},
		{
			name: "smallest_key_wins_when_self_is_smallest",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "a", "graf-ns", "graf"),
				mkGrafanaCR("ns1", "b", "graf-ns", "graf"),
			},
			wantOwner: "ns1/a",
			wantSelf:  true,
		},
		{
			name: "self_blocked_when_a_smaller_key_targets_same_instance",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "b", "graf-ns", "graf"),
				mkGrafanaCR("ns1", "a", "graf-ns", "graf"),
			},
			wantOwner: "ns1/a",
			wantSelf:  false,
		},
		{
			name: "different_instances_do_not_collide",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "b", "graf-ns", "graf-1"),
				mkGrafanaCR("ns1", "a", "graf-ns", "graf-2"),
			},
			wantOwner: "ns1/b",
			wantSelf:  true,
		},
		{
			name: "three_crs_same_instance_smallest_wins",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "m", "graf-ns", "graf"),
				mkGrafanaCR("ns1", "z", "graf-ns", "graf"),
				mkGrafanaCR("ns0", "z", "graf-ns", "graf"),
			},
			wantOwner: "ns0/z",
			wantSelf:  false,
		},
		{
			name:      "empty_target_cr_owns_itself",
			all:       []extv1alpha1.Grafana{mkGrafanaCR("ns1", "a", "", "")},
			wantOwner: "ns1/a",
			wantSelf:  true,
		},
		{
			name: "empty_target_sibling_is_ignored",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "b", "graf-ns", "graf"),
				mkGrafanaCR("ns0", "a", "", ""), // misconfigured; must not steal ownership
			},
			wantOwner: "ns1/b",
			wantSelf:  true,
		},
		{
			name: "namespace_disambiguates_same_server_name",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "a", "graf-ns", "graf"),
				mkGrafanaCR("ns1", "a", "other-ns", "graf"), // same server name, different ns → different instance
			},
			wantOwner: "ns1/a",
			wantSelf:  true,
		},
		{
			// Half-specified targets (name only, no server namespace) are NOT valid
			// instance references — they must not collide on a bogus "/graf" key and
			// block each other; OperatorConfig validation reports the real problem.
			name: "half_specified_targets_do_not_collide",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "a", "", "graf"),
				mkGrafanaCR("ns2", "b", "", "graf"),
			},
			wantOwner: "ns1/a",
			wantSelf:  true,
		},
		{
			name: "whitespace_only_target_owns_itself",
			all: []extv1alpha1.Grafana{
				mkGrafanaCR("ns1", "a", "  ", "  "),
			},
			wantOwner: "ns1/a",
			wantSelf:  true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			self := &tt.all[0]
			owner, isSelf := designatedInstanceOwner(self, tt.all)
			if owner != tt.wantOwner {
				t.Errorf("owner = %q, want %q", owner, tt.wantOwner)
			}
			if isSelf != tt.wantSelf {
				t.Errorf("isOwner = %v, want %v", isSelf, tt.wantSelf)
			}
		})
	}
}

// Ownership must go to the longest-established CR — a newer duplicate that sorts
// earlier lexicographically must NOT be able to seize the instance, and a
// terminating sibling must not count as a competitor.
func TestDesignatedInstanceOwner_EstablishedWins(t *testing.T) {
	t.Parallel()

	// "dev/..." sorts before "tenant-ops/..." but is created an hour later.
	established := withCreation(mkGrafanaCR("tenant-ops", "grafana-ext", "gns", "graf"), 1000)
	newcomer := withCreation(mkGrafanaCR("dev", "grafana-ext", "gns", "graf"), 4600)

	t.Run("newcomer_cannot_steal_from_established", func(t *testing.T) {
		t.Parallel()
		all := []extv1alpha1.Grafana{newcomer, established} // self = newcomer
		owner, isSelf := designatedInstanceOwner(&all[0], all)
		if owner != "tenant-ops/grafana-ext" {
			t.Errorf("owner = %q, want tenant-ops/grafana-ext (older, established)", owner)
		}
		if isSelf {
			t.Error("the younger duplicate must be blocked, not made owner")
		}
	})

	t.Run("established_remains_owner", func(t *testing.T) {
		t.Parallel()
		all := []extv1alpha1.Grafana{established, newcomer} // self = established
		owner, isSelf := designatedInstanceOwner(&all[0], all)
		if owner != "tenant-ops/grafana-ext" || !isSelf {
			t.Errorf("established must remain owner: owner=%q isSelf=%v", owner, isSelf)
		}
	})

	t.Run("terminating_sibling_is_not_a_candidate", func(t *testing.T) {
		t.Parallel()
		// The established sibling (older + lex-smaller) is being deleted; the
		// live survivor must take over rather than be blocked forever.
		dying := withDeletion(withCreation(mkGrafanaCR("aa", "old", "gns", "graf"), 1000), 9000)
		survivor := withCreation(mkGrafanaCR("zz", "new", "gns", "graf"), 5000)
		all := []extv1alpha1.Grafana{survivor, dying} // self = survivor
		owner, isSelf := designatedInstanceOwner(&all[0], all)
		if owner != "zz/new" || !isSelf {
			t.Errorf("survivor must own when the established sibling is terminating: owner=%q isSelf=%v", owner, isSelf)
		}
	})

	t.Run("terminating_self_yields_to_live_sibling", func(t *testing.T) {
		t.Parallel()
		dyingSelf := withDeletion(withCreation(mkGrafanaCR("aa", "self", "gns", "graf"), 1000), 9000)
		live := withCreation(mkGrafanaCR("zz", "other", "gns", "graf"), 5000)
		all := []extv1alpha1.Grafana{dyingSelf, live} // self = dyingSelf
		owner, isSelf := designatedInstanceOwner(&all[0], all)
		if owner != "zz/other" || isSelf {
			t.Errorf("terminating self must yield: owner=%q isSelf=%v", owner, isSelf)
		}
	})

	t.Run("lone_terminating_self_proceeds", func(t *testing.T) {
		t.Parallel()
		dyingSelf := withDeletion(mkGrafanaCR("aa", "self", "gns", "graf"), 9000)
		all := []extv1alpha1.Grafana{dyingSelf}
		owner, isSelf := designatedInstanceOwner(&all[0], all)
		if owner != "aa/self" || !isSelf {
			t.Errorf("lone terminating self should proceed (no competitor): owner=%q isSelf=%v", owner, isSelf)
		}
	})

	t.Run("equal_timestamp_falls_back_to_lexicographic", func(t *testing.T) {
		t.Parallel()
		a := withCreation(mkGrafanaCR("ns1", "a", "gns", "graf"), 1000)
		b := withCreation(mkGrafanaCR("ns1", "b", "gns", "graf"), 1000)
		all := []extv1alpha1.Grafana{b, a} // self = b
		owner, isSelf := designatedInstanceOwner(&all[0], all)
		if owner != "ns1/a" || isSelf {
			t.Errorf("equal timestamps must tiebreak on key: owner=%q isSelf=%v", owner, isSelf)
		}
	})
}
