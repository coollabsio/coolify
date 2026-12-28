package previews

import (
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/phpvalue"
	"app/models"
)

func domainsOf(app *models.Application) *compose.Application {
	return &compose.Application{
		Resource: compose.Resource{UUID: app.UUID, Generator: compose.RandomGenerator{}}, FQDN: app.FQDN,
		ComposeDomains: app.DockerComposeDomains, DomainPortOverrides: portsOf(app.DomainPortOverrides),
		PreviewURLTemplate: app.PreviewURLTemplate,
	}
}

// DomainOf is $preview->generatedPreviewDomain(): a domain of the application in its preview URL template. port is nil
// without a port.
func DomainOf(app *models.Application, preview *models.ApplicationPreview, domain string) (url string, port *int, err error) {
	return compose.PreviewDomainOf(domainsOf(app), &compose.Preview{ID: int(preview.ID), PullRequestID: int(preview.PullRequestID)}, domain)
}

// GenerateURL is generateUrl() on the server of the application.
func GenerateURL(u *apiwrite.Unit, app *models.Application, prefix string) (string, error) {
	id, err := u.DestinationServer(phpvalue.OrEmpty(app.DestinationType), app.DestinationID)
	if err != nil {
		return "", err
	}
	server, err := composestore.LoadServer(u, id)
	if err != nil {
		return "", err
	}
	return server.GenerateURL(prefix), nil
}
