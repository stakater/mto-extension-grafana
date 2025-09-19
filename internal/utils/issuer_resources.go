package utils

const (
	IdpSecretName = "grafana-sso-credentials"
	IdpHost       = "fake-issuer.com"
	IdpURL        = "https://" + IdpHost
	ClientId      = "fake-client"
	ClientSecret  = "fake-secret"
	RedirectURI   = "https://grafana.external.url/login/generic_oauth"
)
