package controller

import (
	"strings"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

// instanceServerKey identifies the Grafana instance an extension CR targets.
// Two extension CRs with the same key manage the same Grafana — an unsupported
// topology: org / datasource / dashboard discovery is global-per-instance and
// carries no per-CR ownership, so the two CRs would delete each other's
// aggregated-view orgs and mirrors (and race on tenant orgs). See the
// instance-ownership guard in doReconcile. Parts are trimmed so incidental
// whitespace can't split two references to the same instance into distinct keys.
func instanceServerKey(ext *extv1alpha1.Grafana) string {
	return strings.TrimSpace(ext.Spec.Server.Namespace) + "/" + strings.TrimSpace(ext.Spec.Server.Name)
}

// hasServerTarget reports whether the CR FULLY names a Grafana instance — BOTH
// namespace and name. A half-specified target (e.g. name only) is a
// misconfiguration that OperatorConfig validation reports precisely (namespace
// required); the ownership guard must not engage on it. With an OR check, two
// name-only CRs would collide on a bogus key like "/grafana" and one would be
// Blocked with a misleading duplicate-instance error instead of the real
// validation failure.
func hasServerTarget(ext *extv1alpha1.Grafana) bool {
	return strings.TrimSpace(ext.Spec.Server.Name) != "" &&
		strings.TrimSpace(ext.Spec.Server.Namespace) != ""
}

// designatedInstanceOwner picks the single extension Grafana CR allowed to
// manage a target instance. Ownership goes to the LONGEST-ESTABLISHED CR
// (earliest CreationTimestamp), so a newly-applied duplicate can never seize the
// instance — and its content — from the CR already managing it. Ties (same
// creation second) break on <namespace>/<name> for determinism. A CR being
// deleted (DeletionTimestamp set) is not a candidate: a terminating sibling must
// not hold ownership and block the survivor. Returning a single deterministic
// winner (instead of blocking everyone) keeps the instance managed by exactly
// one CR rather than causing a management outage. It returns the winner's key
// and whether self is that winner. A CR with no Server target is always its own
// owner.
func designatedInstanceOwner(self *extv1alpha1.Grafana, all []extv1alpha1.Grafana) (owner string, isOwner bool) {
	selfKey := self.Namespace + "/" + self.Name
	if !hasServerTarget(self) {
		return selfKey, true
	}
	target := instanceServerKey(self)

	var winner *extv1alpha1.Grafana
	consider := func(g *extv1alpha1.Grafana) {
		if !hasServerTarget(g) || instanceServerKey(g) != target || g.DeletionTimestamp != nil {
			return
		}
		if winner == nil || ownershipLess(g, winner) {
			winner = g
		}
	}
	// Consider self from its authoritative copy first — the cache listing may lag
	// behind self's own creation or deletion.
	consider(self)
	for i := range all {
		if all[i].Namespace == self.Namespace && all[i].Name == self.Name {
			continue // already considered via the authoritative self copy
		}
		consider(&all[i])
	}
	// winner == nil only when self is terminating and no live sibling targets the
	// instance — no competitor to guard against, so let self proceed.
	if winner == nil {
		return selfKey, true
	}
	winnerKey := winner.Namespace + "/" + winner.Name
	return winnerKey, winnerKey == selfKey
}

// ownershipLess reports whether a is a stronger instance-ownership candidate than
// b: the earlier CreationTimestamp wins; on an equal timestamp (creation is only
// second-granular, so ties are realistic) the smaller <namespace>/<name> wins.
func ownershipLess(a, b *extv1alpha1.Grafana) bool {
	at, bt := a.CreationTimestamp.Time, b.CreationTimestamp.Time
	if !at.Equal(bt) {
		return at.Before(bt)
	}
	return a.Namespace+"/"+a.Name < b.Namespace+"/"+b.Name
}
