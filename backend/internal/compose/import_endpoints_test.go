package compose

import "testing"

func TestEndpointUpgradePreservesClearedDomains(t *testing.T) {
	part := &Part{Name: "web"}
	service := &Service{Parts: []*Part{part}, Resource: Resource{
		Server:     &Server{WildcardDomain: "https://example.com"},
		ComposeRaw: "services:\n  web:\n    environment: [SERVICE_URL_BACKEND_3210, SERVICE_URL_SITE_3211]\n",
	}}
	if err := ImportEndpoints(service, part); err != nil {
		t.Fatal(err)
	}
	if part.FQDN != nil || !part.IsDomainRemoved || part.DomainEndpoints == nil || part.DomainEndpoints.Len() != 0 {
		t.Fatalf("cleared domains were not preserved: %+v", part)
	}
}

func TestEndpointUpgradeKeepsOnlyExistingMinioDomain(t *testing.T) {
	part := &Part{Name: "minio", Image: ptr("minio/minio")}
	server := &Variable{Key: "MINIO_SERVER_URL", Value: ptr("")}
	service := &Service{Parts: []*Part{part}, Resource: Resource{
		Server:    &Server{WildcardDomain: "https://example.com"},
		Variables: []*Variable{server, {Key: "MINIO_BROWSER_REDIRECT_URL", Value: ptr("https://console.example.com:9001")}},
	}}
	if err := ImportEndpoints(service, part); err != nil {
		t.Fatal(err)
	}
	if *server.Value != "" || part.FQDN == nil || *part.FQDN != "https://console.example.com" || part.DomainEndpoints.Get(*part.FQDN) != "console" {
		t.Fatalf("unexpected MinIO domains: %+v", part)
	}
}
