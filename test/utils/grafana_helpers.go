package utils

import "fmt"

// Stubbed out for TDD Red phase.
// Later: implement with net/http calls to Grafana API.

func FetchOrgIDByName(grafanaAPI, name string) (int, error) {
	return -1, fmt.Errorf("not implemented")
}

func OrgHasDatasource(grafanaAPI, orgName, datasourceName string) (bool, error) {
	return false, fmt.Errorf("not implemented")
}
