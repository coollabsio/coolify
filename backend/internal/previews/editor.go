package previews

import (
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/models"
)

func domainsOf(app *apiwrite.Record) *compose.Application {
	return &compose.Application{
		Resource: compose.Resource{UUID: app.UUID(), Generator: compose.RandomGenerator{}}, FQDN: textOrNil(app, "fqdn"),
		ComposeDomains: textOrNil(app, "docker_compose_domains"), DomainPortOverrides: array(app, "domain_port_overrides"),
		PreviewURLTemplate: app.Text("preview_url_template"),
	}
}

// DomainOf is $preview->generatedPreviewDomain(): a domain of the application in its preview URL template. port is nil
// without a port.
func DomainOf(app *apiwrite.Record, preview *models.ApplicationPreview, domain string) (url string, port *int, err error) {
	return compose.PreviewDomainOf(domainsOf(app), &compose.Preview{ID: int(preview.ID), PullRequestID: int(preview.PullRequestID)}, domain)
}

// GenerateURL is generateUrl() on the server of the application.
func GenerateURL(u *apiwrite.Unit, app *apiwrite.Record, prefix string) (string, error) {
	id, err := serverOf(u, app)
	if err != nil {
		return "", err
	}
	server, err := composestore.LoadServer(u, id)
	if err != nil {
		return "", err
	}
	return server.GenerateURL(prefix), nil
}
