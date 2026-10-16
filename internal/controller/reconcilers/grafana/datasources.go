package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/spyzhov/ajson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	datasourceTypeLoki     = "loki"
	datasourceTypeTempo    = "tempo"
	secureJsonHeaderPrefix = "httpHeaderValue"
)

// ErrInvalidTenantDatasource marks a permanent datasource misconfiguration
// (no X-Scope-OrgID header, empty or oversized UID). Sync treats it as
// non-fatal — skip the datasource instead of failing the stage and requeueing,
// since retrying cannot fix a bad CR.
var ErrInvalidTenantDatasource = errors.New("datasource cannot be tenant-scoped")

type DatasourcesReconciler struct {
	client    client.Client
	apiReader client.Reader
	apiClient api.Client
}

func NewDatasourcesReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &DatasourcesReconciler{
		client:    deps.Client,
		apiReader: deps.APIReader,
	}
}

func (r *DatasourcesReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Datasources")

	log.V(1).Info("starting reconciliation")
	if cr == nil {
		log.Info("no Grafana CR provided; skipping")
		return metav1.ConditionTrue, nil
	}

	// Acquire/refresh API client
	apiClient, err := getOrInitApiClient(ctx, r.client, r.apiReader, cr)
	if err != nil {
		log.Error(err, "failed to get Grafana API client")
		return metav1.ConditionFalse, err
	}
	r.apiClient = apiClient
	log.V(1).Info("Grafana API client ready")

	// Discover candidate datasources
	datasources, err := r.getSynchronizedDatasources(ctx, cr)
	if err != nil {
		log.Error(err, "failed to list GrafanaDatasource CRs")
		return metav1.ConditionFalse, err
	}
	log.Info("discovered synchronized datasources",
		"count", len(datasources),
		"namespace", cr.Spec.Server.Namespace)

	skippedCRs := detectDuplicateDatasources(ctx, datasources, vars)
	readers := tenantReaderPolicyFor(cr, vars)
	// warn records a data source warning in status.tenantReaderWarnings, not as
	// a tenant error: a warning must not mark a tenant Failed, and it must not
	// keep Ready from Success.
	warn := func(source *grafanav1beta1.GrafanaDatasource, warning string) {
		log.Info("datasource needs a check with tenant readers on", "resource", source.Name, "warning", warning)
		vars.TenantReaderWarnings = append(vars.TenantReaderWarnings,
			fmt.Sprintf("GrafanaDatasource %s/%s: %s", source.Namespace, source.Name, warning))
	}

	vars.Datasources = map[string]string{}
	validDatasources := make([]*grafanav1beta1.GrafanaDatasource, 0, len(datasources))
	for _, source := range datasources {
		baseType := source.Spec.Datasource.Type
		baseUID := source.Spec.Datasource.UID
		if baseUID == "" {
			log.Info("skipping datasource with empty UID", "type", baseType, "name", source.Name)
			continue
		}
		if _, skipped := skippedCRs[source.Name]; skipped {
			log.Info("skipping newer duplicate datasource", "name", source.Name, "uid", baseUID)
			continue
		}
		vars.Datasources[baseUID] = baseType
		validDatasources = append(validDatasources, source)
		if cr.Spec.TenantReadersEnabled() {
			for _, warning := range tenantReaderWarnings(source) {
				warn(source, warning)
			}
		}
		log.V(1).Info("base datasource discovered", "type", baseType, "uid", baseUID, "name", source.Name)
	}
	datasources = validDatasources
	vars.TenantReaderWarningsChecked = true

	// Guard: organizations must be present for per-tenant sync
	if len(vars.Organisations) == 0 {
		log.Info("no Organisations provided; skipping datasource sync")
		return metav1.ConditionTrue, nil
	}
	log.Info("synchronizing datasources per organisation", "orgCount", len(vars.Organisations))

	protectedUIDs, protectedErr := r.buildDatasourceProtectedUIDs(ctx, cr, vars)
	if protectedErr != nil {
		log.Error(protectedErr, "skipping orphan cleanup to avoid mass deletion")
	}

	// urlChecked holds the Tempo data sources whose built URL was checked; the
	// URL is the same in every org.
	urlChecked := map[string]bool{}
	var errs []error
	// succeededOrgs counts orgs whose writes all worked, also when a copy was
	// written without a token: one failed write elsewhere must then not stop
	// the pipeline.
	var succeededOrgs int
	for _, org := range vars.Organisations {
		// Aggregated-view orgs are handled by AggregatedViewsReconciler; the
		// per-tenant logic here would set X-Scope-OrgID to the aggregated-view
		// org name, which is wrong for the source-tenant scoping we need.
		if org.Status == extv1alpha1.TenantOrgStatusAggregated {
			continue
		}

		orgLog := log.WithValues("tenant", org.Name, "orgID", org.OrgID64)
		orgLog.Info("begin tenant datasource sync")

		orgHadError := false
		for _, source := range datasources {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
				orgLog.V(1).Info("skipping datasource due to scaffolding annotations", "resource", source.Name)
				continue
			}
			orgLog.V(1).Info("processing datasource CR", "crName", source.Name, "baseUID", source.Spec.Datasource.UID, "baseType", source.Spec.Datasource.Type)

			// Build model from CR
			datasource, err := r.modelFor(ctx, readers, source)
			if err != nil {
				orgLog.Error(err, "failed to build datasource model from GrafanaDatasource", "resource", source.Name)
				vars.RecordTenantError(org.Name, err)
				errs = append(errs, fmt.Errorf("org %s: build model %s: %w", org.Name, source.Name, err))
				orgHadError = true
				continue
			}
			if key := source.Namespace + "/" + source.Name; readers.applies(source) && datasource.Type == datasourceTypeTempo && !urlChecked[key] {
				urlChecked[key] = true
				for _, warning := range tempoURLWarnings(datasource.URL, cr) {
					warn(source, warning)
				}
			}
			orgLog.V(1).Info("built base datasource model",
				"uid", datasource.UID,
				"type", datasource.Type,
				"url", redactedURL(datasource.URL))

			// Apply tenant customizations (uid suffix, header, loki url)
			if err := r.changeTenant(ctx, org, datasource, source, readers); err != nil {
				switch {
				case errors.Is(err, ErrInvalidTenantDatasource):
					// Permanent misconfig: skip this datasource (logged + recorded in
					// status) without failing the stage, so other datasources/tenants
					// still sync and we don't requeue on something a retry can't fix.
					// Not appended to errs (the stage must stay green), but the org is
					// missing a requested datasource, so it must not be marked synced
					// below — status would otherwise claim success while the stale
					// clone keeps serving the old config.
					orgLog.Info("skipping datasource: not tenant-scopable; fix the GrafanaDatasource CR",
						"resource", source.Name, "reason", err.Error())
					vars.RecordTenantError(org.Name, err)
					orgHadError = true
					continue
				case errors.Is(err, ErrTenantReaderNotReady):
					// Write the copy with an empty Authorization value: the copy may
					// still hold the shared token, which reads every tenant. Not in
					// errs, so the other stages still run; the TenantReaders
					// condition already reports the cause.
					// Not orgHadError: this write works, so the org still counts for
					// the stage. No tenant error here: the TenantReaders stage has
					// recorded the cause, and a second record would overwrite
					// another error of this org.
					orgLog.Error(err, "writing datasource without a token: the tenant has no reader token", "resource", source.Name)
				default:
					orgLog.Error(err, "failed to tenant-adjust datasource", "resource", source.Name)
					vars.RecordTenantError(org.Name, err)
					errs = append(errs, fmt.Errorf("org %s: tenant-adjust %s: %w", org.Name, source.Name, err))
					orgHadError = true
					continue
				}
			}
			orgLog.Info("tenant-adjusted datasource",
				"finalUID", datasource.UID,
				"type", datasource.Type,
				"url", redactedURL(datasource.URL))

			// Sync to Grafana (Update is used as upsert by our client — if not, this will 404)
			orgLog.Info("updating datasource in Grafana", "targetUID", datasource.UID)

			_, err = r.apiClient.UpsertDatasourceInOrg(ctx, org.OrgID64, datasource.UID, datasource)
			if err != nil {
				orgLog.Error(err, "failed to upsert datasource", "uid", datasource.UID, "org", org.OrgID64)
				vars.RecordTenantError(org.Name, err)
				errs = append(errs, fmt.Errorf("org %s: upsert %s: %w", org.Name, datasource.UID, err))
				orgHadError = true
				continue
			}

			orgLog.Info("datasource synchronized in Grafana", "targetUID", datasource.UID)
		}

		if !orgHadError {
			vars.MarkTenantSynced(org.Name, time.Now())
			succeededOrgs++
		}
		orgLog.Info("finished tenant datasource sync")
	}

	if protectedErr == nil {
		r.cleanupOrphanDatasources(ctx, vars.Organisations, protectedUIDs)
	}

	log.V(1).Info("reconciliation complete")
	if len(errs) > 0 && succeededOrgs == 0 {
		return metav1.ConditionFalse, errors.Join(errs...)
	}
	return metav1.ConditionTrue, nil
}

// buildDatasourceProtectedUIDs builds a per-org set of datasource UIDs that must not be
// deleted during orphan cleanup. Built from ALL eligible CRs (regardless of sync status)
// so orphan cleanup won't delete tenant datasources whose base CR exists but is temporarily unhealthy.
func (r *DatasourcesReconciler) buildDatasourceProtectedUIDs(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) (map[int64]map[string]struct{}, error) {
	log := logf.FromContext(ctx).WithName("buildDatasourceProtectedUIDs")

	eligible, eligibleErr := r.getEligibleDatasources(ctx, cr)
	if eligibleErr != nil {
		return nil, fmt.Errorf("failed to list eligible datasources for orphan protection: %w", eligibleErr)
	}
	protectedUIDs := map[int64]map[string]struct{}{}
	for _, org := range vars.Organisations {
		protectedUIDs[org.OrgID64] = map[string]struct{}{}
		for _, source := range eligible {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
				continue
			}
			baseUID := source.Spec.Datasource.UID
			if baseUID == "" {
				continue
			}
			// Must match the pushed UID exactly (changeTenant), or a live
			// datasource could be treated as an orphan and deleted.
			protectedUIDs[org.OrgID64][deriveTenantDatasourceUID(baseUID, org.Name)] = struct{}{}
		}
	}
	log.V(1).Info("built orphan protection set", "orgCount", len(protectedUIDs))
	return protectedUIDs, nil
}

// detectDuplicateDatasources finds datasources with duplicate UIDs or names,
// keeps the oldest CR (by CreationTimestamp), and records errors for newer duplicates.
// Returns a set of CR names that should be skipped during sync.
func detectDuplicateDatasources(ctx context.Context, datasources []*grafanav1beta1.GrafanaDatasource, vars *extv1alpha1.OperatorReconcileVars) map[string]struct{} {
	log := logf.FromContext(ctx).WithName("detectDuplicateDatasources")

	type seenEntry struct {
		crName    string
		createdAt metav1.Time
	}
	seenUIDs := map[string]seenEntry{}  // baseUID -> oldest CR
	seenNames := map[string]seenEntry{} // datasource name -> oldest CR
	skippedCRs := map[string]struct{}{}

	for _, source := range datasources {
		baseUID := source.Spec.Datasource.UID
		if baseUID == "" {
			continue
		}
		if existing, ok := seenUIDs[baseUID]; ok {
			older, newer := existing.crName, source.Name
			if source.CreationTimestamp.Before(&existing.createdAt) {
				older, newer = source.Name, existing.crName
				seenUIDs[baseUID] = seenEntry{crName: source.Name, createdAt: source.CreationTimestamp}
			}
			skippedCRs[newer] = struct{}{}
			dupErr := fmt.Errorf("duplicate datasource UID %q: GrafanaDatasource %q conflicts with older %q — skipping the newer CR", baseUID, newer, older)
			log.Error(dupErr, "duplicate datasource UID detected")
			vars.RecordTenantError(newer, dupErr)
		} else {
			seenUIDs[baseUID] = seenEntry{crName: source.Name, createdAt: source.CreationTimestamp}
		}

		dsName := source.Spec.Datasource.Name
		if dsName != "" {
			if existing, ok := seenNames[dsName]; ok {
				older, newer := existing.crName, source.Name
				if source.CreationTimestamp.Before(&existing.createdAt) {
					older, newer = source.Name, existing.crName
					seenNames[dsName] = seenEntry{crName: source.Name, createdAt: source.CreationTimestamp}
				}
				if _, alreadySkipped := skippedCRs[newer]; !alreadySkipped {
					skippedCRs[newer] = struct{}{}
					dupErr := fmt.Errorf("duplicate datasource name %q: GrafanaDatasource %q conflicts with older %q — skipping the newer CR", dsName, newer, older)
					log.Error(dupErr, "duplicate datasource name detected")
					vars.RecordTenantError(newer, dupErr)
				}
			} else {
				seenNames[dsName] = seenEntry{crName: source.Name, createdAt: source.CreationTimestamp}
			}
		}
	}

	return skippedCRs
}

func (r *DatasourcesReconciler) getSynchronizedDatasources(ctx context.Context, cr *extv1alpha1.Grafana) ([]*grafanav1beta1.GrafanaDatasource, error) {
	log := logf.FromContext(ctx).WithName("getSynchronizedDatasources")

	datasourceList := &grafanav1beta1.GrafanaDatasourceList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
	}
	if err := r.client.List(ctx, datasourceList, opts...); err != nil {
		log.Error(err, "failed listing GrafanaDatasource objects", "namespace", cr.Spec.Server.Namespace)
		return nil, err
	}
	if len(datasourceList.Items) == 0 {
		log.Info("no GrafanaDatasource objects found", "namespace", cr.Spec.Server.Namespace)
		return nil, nil
	}

	var datasources = make([]*grafanav1beta1.GrafanaDatasource, 0, len(datasourceList.Items))
	for i := range datasourceList.Items {
		ds := &datasourceList.Items[i]

		if !ds.Spec.AllowCrossNamespaceImport {
			log.V(1).Info("skipping: AllowCrossNamespaceImport=false", "resource", ds.Name)
			continue
		}

		// Must have condition DatasourceSynchronized=True
		hasSyncTrue := false
		if len(ds.Status.Conditions) == 0 {
			log.V(1).Info("skipping: no status conditions", "resource", ds.Name)
			continue
		}
		for _, c := range ds.Status.Conditions {
			log.V(2).Info("datasource condition", "resource", ds.Name, "type", c.Type, "status", c.Status, "reason", c.Reason)
			if c.Type == "DatasourceSynchronized" && c.Status == metav1.ConditionTrue {
				hasSyncTrue = true
			}
		}
		if !hasSyncTrue {
			log.V(1).Info("skipping: not synchronized", "resource", ds.Name)
			continue
		}

		log.V(1).Info("eligible datasource",
			"resource", ds.Name,
			"type", ds.Spec.Datasource.Type,
			"uid", ds.Spec.Datasource.UID)
		datasources = append(datasources, ds)
	}

	log.Info("eligible synchronized datasources", "count", len(datasources))
	return datasources, nil
}

// getEligibleDatasources returns all GrafanaDatasource CRs that have
// AllowCrossNamespaceImport=true, regardless of their sync status.
// Used to build the orphan-protection set so that temporarily-unhealthy
// CRs don't have their tenant datasources deleted.
func (r *DatasourcesReconciler) getEligibleDatasources(ctx context.Context, cr *extv1alpha1.Grafana) ([]*grafanav1beta1.GrafanaDatasource, error) {
	log := logf.FromContext(ctx).WithName("getEligibleDatasources")

	datasourceList := &grafanav1beta1.GrafanaDatasourceList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
	}
	if err := r.client.List(ctx, datasourceList, opts...); err != nil {
		log.Error(err, "failed listing GrafanaDatasource objects", "namespace", cr.Spec.Server.Namespace)
		return nil, err
	}
	if len(datasourceList.Items) == 0 {
		return nil, nil
	}

	var datasources = make([]*grafanav1beta1.GrafanaDatasource, 0, len(datasourceList.Items))
	for i := range datasourceList.Items {
		ds := &datasourceList.Items[i]
		if !ds.Spec.AllowCrossNamespaceImport {
			log.V(2).Info("skipping: AllowCrossNamespaceImport=false", "resource", ds.Name)
			continue
		}
		if ds.Spec.Datasource == nil {
			log.V(2).Info("skipping: nil Datasource spec", "resource", ds.Name)
			continue
		}
		datasources = append(datasources, ds)
	}

	log.V(1).Info("eligible datasources (any sync status)", "count", len(datasources))
	return datasources, nil
}

func (r *DatasourcesReconciler) buildDatasourceModel(ctx context.Context, cr *grafanav1beta1.GrafanaDatasource) (*api.GrafanaDataSource, error) {
	return r.buildModel(ctx, cr, nil)
}

// buildModel builds the data source model from the CR. A valuesFrom entry
// whose targetPath is in skipTargets is not applied, and its Secret is not read.
func (r *DatasourcesReconciler) buildModel(ctx context.Context, cr *grafanav1beta1.GrafanaDatasource, skipTargets map[string]struct{}) (*api.GrafanaDataSource, error) {
	log := logf.FromContext(ctx).WithName("buildDatasourceModel")

	if cr.Spec.Datasource == nil {
		return nil, fmt.Errorf("datasource spec is nil for %s/%s", cr.Namespace, cr.Name)
	}

	initialBytes, err := json.Marshal(cr.Spec.Datasource)
	if err != nil {
		e := fmt.Errorf("encoding existing datasource model as json: %w", err)
		log.Error(e, "failed to encode datasource", "resource", cr.Name)
		return nil, e
	}

	jsonRoot, err := ajson.Unmarshal(initialBytes)
	if err != nil {
		e := fmt.Errorf("parsing marshaled json as abstract json: %w", err)
		log.Error(e, "failed to parse datasource json", "resource", cr.Name)
		return nil, e
	}

	// Ensure UID present/overridden from CR (CustomUIDOrUID handles defaulting)
	if err := jsonRoot.AppendObject("uid", ajson.StringNode("", cr.CustomUIDOrUID())); err != nil {
		e := fmt.Errorf("overriding uid: %w", err)
		log.Error(e, "failed to set uid", "resource", cr.Name)
		return nil, e
	}

	// Apply ValuesFrom substitutions
	if len(cr.Spec.ValuesFrom) > 0 {
		log.V(1).Info("applying ValuesFrom overrides", "resource", cr.Name, "count", len(cr.Spec.ValuesFrom))
	}
	for _, override := range cr.Spec.ValuesFrom {
		if _, skip := skipTargets[override.TargetPath]; skip {
			log.V(1).Info("skipping shared token; the tenant reader token replaces it", "targetPath", override.TargetPath)
			continue
		}
		val, key, err := getReferencedValue(ctx, r.client, r.apiReader, cr, override.ValueFrom)
		if err != nil {
			return nil, fmt.Errorf("getting referenced value: %w", err)
		}

		nodes, err := jsonRoot.JSONPath("$." + override.TargetPath)
		if err != nil {
			return nil, fmt.Errorf("getting nodes to override: %w", err)
		}

		for _, n := range nodes {
			currentValue, err := n.GetString()
			if err != nil {
				return nil, fmt.Errorf("cannot replace non string field: %w", err)
			}
			substitution := strings.ReplaceAll(currentValue, fmt.Sprintf("${%v}", key), val)
			substitution = strings.ReplaceAll(substitution, fmt.Sprintf("$%v", key), val)

			log.V(1).Info("override applied",
				"targetPath", override.TargetPath,
				"key", key,
				"valueLen", len(val))

			if err := n.SetString(substitution); err != nil {
				return nil, fmt.Errorf("setting new value for field: %w", err)
			}
		}
	}

	// Remove status if present (prevents model decode failures)
	if jsonRoot.HasKey("status") {
		status, err := jsonRoot.GetKey("status")
		if err != nil {
			e := fmt.Errorf("getting status field: %w", err)
			log.Error(e, "failed getting status", "resource", cr.Name)
			return nil, e
		}
		if err = status.Delete(); err != nil {
			e := fmt.Errorf("deleting status field from datasource model: %w", err)
			log.Error(e, "failed to delete status field", "resource", cr.Name)
			return nil, e
		}
	}

	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		e := fmt.Errorf("encoding expanded datasource model as json: %w", err)
		log.Error(e, "failed to encode expanded datasource", "resource", cr.Name)
		return nil, e
	}

	var res api.GrafanaDataSource
	if err = json.Unmarshal(newBytes, &res); err != nil {
		e := fmt.Errorf("deserializing expanded datasource model from json: %w", err)
		log.Error(e, "failed to deserialize datasource", "resource", cr.Name)
		return nil, e
	}

	log.V(1).Info("base datasource model ready",
		"resource", cr.Name,
		"uid", res.UID,
		"type", res.Type,
		"url", redactedURL(res.URL))

	return &res, nil
}

func (r *DatasourcesReconciler) getTenantHeader(datasource *api.GrafanaDataSource) (int, error) {
	if datasource.JsonData == nil {
		return 0, fmt.Errorf("jsonData is nil (expected httpHeaderName<N>=X-Scope-OrgID): %w", ErrInvalidTenantDatasource)
	}
	// Expect jsonData to have httpHeaderName<N>: "X-Scope-OrgID"
	for k, v := range datasource.JsonData.MustMap() {
		if strings.HasPrefix(k, "httpHeaderName") && v == "X-Scope-OrgID" {
			headerId := strings.TrimPrefix(k, "httpHeaderName")
			return strconv.Atoi(headerId)
		}
	}
	return 0, fmt.Errorf("tenant header not found in jsonData (expected httpHeaderName<N>=X-Scope-OrgID): %w", ErrInvalidTenantDatasource)
}

func (r *DatasourcesReconciler) changeTenant(ctx context.Context, org *extv1alpha1.TenantOrg, datasource *api.GrafanaDataSource, source *grafanav1beta1.GrafanaDatasource, readers tenantReaderPolicy) error {
	log := logf.FromContext(ctx).WithName("Datasources.changeTenant")

	// Validate base UID before constructing tenant-scoped UID
	baseUID := source.Spec.Datasource.UID
	if baseUID == "" {
		return fmt.Errorf("datasource %s has empty spec.datasource.uid; a non-empty UID is required for tenant-scoped sync: %w", source.Name, ErrInvalidTenantDatasource)
	}

	// Set OrgID (for completeness; org scoping is done via request header on the HTTP side)
	oldUID := datasource.UID
	datasource.OrgID = org.OrgID64
	// deriveTenantDatasourceUID keeps the natural "<base>-<tenant>" form when it
	// fits Grafana's UID limit and hash-compresses it when it doesn't, so long
	// tenant names still get a valid tenant-scoped datasource instead of erroring.
	datasource.UID = deriveTenantDatasourceUID(baseUID, org.Name)

	headerId, err := r.getTenantHeader(datasource)
	if err != nil {
		log.Error(err, "failed to locate X-Scope-OrgID header index",
			"resource", source.Name,
			"baseUID", oldUID,
			"tenant", org.Name)
		return err
	}

	if datasource.SecureJsonData == nil {
		datasource.SecureJsonData = map[string]string{}
	}
	headerKey := secureJsonHeaderPrefix + strconv.Itoa(headerId)
	datasource.SecureJsonData[headerKey] = org.Name

	// Without a token (ErrTenantReaderNotReady, the only error here), finish
	// every other change and return the error last: the caller writes this
	// copy anyway, to remove a stored shared token.
	var readerErr error
	if readers.applies(source) {
		if err := applyTenantReader(datasource, org.Name, readers.token(org.Name)); err != nil {
			readerErr = fmt.Errorf("datasource %s, tenant %s: %w", source.Name, org.Name, err)
		}
	}

	// Adjust Loki base path to include tenant
	if datasource.Type == datasourceTypeLoki {
		oldURL := datasource.URL
		parsedURL, err := url.Parse(oldURL)
		if err != nil {
			// Not err: it holds the raw URL, which can hold a password, and the
			// caller puts the returned error into the status.
			err = fmt.Errorf("datasource %s, tenant %s: the Loki URL does not parse", source.Name, org.Name)
			log.Error(err, "failed to parse loki URL")
			return err
		}
		base := path.Dir(path.Clean(parsedURL.Path))
		parsedURL.Path = base + "/" + org.Name + "/"
		parsedURL.RawPath = base + "/" + url.PathEscape(org.Name) + "/"
		datasource.URL = parsedURL.String()
		log.V(1).Info("loki url adjusted for tenant", "old", redactedURL(oldURL), "new", redactedURL(datasource.URL))
	}

	log.Info("tenant mutation applied",
		"tenant", org.Name,
		"finalUID", datasource.UID,
		"headerKey", headerKey,
		"type", datasource.Type,
		"url", redactedURL(datasource.URL))

	return readerErr
}

// cleanupOrphanDatasources deletes tenant-org datasources without a
// matching CR. Aggregated-view orgs are skipped — AggregatedViewsReconciler
// has its own expectedUIDs tracking and would otherwise wipe mirrors.
func (r *DatasourcesReconciler) cleanupOrphanDatasources(
	ctx context.Context,
	orgs []*extv1alpha1.TenantOrg,
	protectedUIDs map[int64]map[string]struct{},
) {
	log := logf.FromContext(ctx).WithName("Datasources.orphanCleanup")
	for _, org := range orgs {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		if org.Status == extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		orgLog := log.WithValues("tenant", org.Name, "orgID", org.OrgID64)
		remote, err := r.apiClient.GetAllDatasourcesInOrg(ctx, org.OrgID64)
		if err != nil {
			orgLog.Error(err, "failed to list datasources for orphan cleanup")
			continue
		}
		for _, ds := range remote {
			if ds == nil {
				continue
			}
			if !shouldDeleteOrphanDS(ds.UID, org.Name, protectedUIDs[org.OrgID64]) {
				continue
			}
			orgLog.Info("deleting orphaned datasource", "uid", ds.UID)
			if _, err := r.apiClient.DeleteDatasourceInOrg(ctx, org.OrgID64, ds.UID); err != nil {
				orgLog.Error(err, "failed to delete orphaned datasource", "uid", ds.UID)
			}
		}
	}
}

// shouldDeleteOrphanDS reports whether a tenant-org datasource is an
// operator-managed clone that no longer has a CR backing it. Tenant clones
// are identified by the "-<tenant>" UID suffix and protected by the set of
// UIDs the current sync still expects.
//
// Note: a clone whose UID was hash-compressed (long tenant names, see
// deriveTenantDatasourceUID) does not carry the "-<tenant>" suffix, so it is
// never treated as an orphan here. This is deliberate — it can never be wrongly
// deleted; the trade-off is that such a clone is not auto-reaped when its CR is
// removed and must be deleted by hand. Long tenant names are rare.
func shouldDeleteOrphanDS(uid, orgName string, protected map[string]struct{}) bool {
	if !strings.HasSuffix(uid, "-"+orgName) {
		return false
	}
	_, ok := protected[uid]
	return !ok
}
