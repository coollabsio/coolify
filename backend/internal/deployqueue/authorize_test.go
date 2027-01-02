package deployqueue

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/models"
	"go.laravel.com/crypt"
)

// The application can start to need a build server while the deployment waits in the queue.
func TestADeploymentOfALimitedMemberNeverBuildsOnABuildServer(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "queue.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE projects(id INTEGER, team_id INTEGER); CREATE TABLE environments(id INTEGER, project_id INTEGER);
 INSERT INTO projects VALUES (1, 5); INSERT INTO environments VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	encrypter, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	service := &apiwrite.Service{DB: db, Crypt: encrypter, Effects: &access.Effects{Writer: db}}
	member := access.Member(9, 5, "member", []byte(`[{"scope":"project","uuid":"project","levels":["write","deploy"]}]`))
	app := &models.Application{EnvironmentID: 1}
	refusal := func(u *apiwrite.Unit, stored any) string {
		deployment := &models.ApplicationDeploymentQueue{}
		if stored != nil {
			deployment.ConfigurationSnapshot = new(models.Secret(stored.(string)))
		}
		reason, err := RefuseBuild(u, app, deployment, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return reason
	}
	if err := service.ActingAsUser(httptest.NewRequest("POST", "/", nil), member).InTx(t.Context(), func(u *apiwrite.Unit) error {
		configuration, err := QueuedConfiguration(u, app, 1)
		if err != nil {
			return err
		}
		if configuration == nil {
			t.Fatal("the deployment does not store that the member has limited access")
		}
		stored, err := encryptedArray(u, nil, configuration)
		if err != nil {
			return err
		}
		if got := refusal(u, stored); got != BuildServerMessage {
			t.Errorf("the deployment of the member: %q", got)
		}
		// PHP can queue the deployment that Go runs.
		if got := refusal(u, encrypter.EncryptString("[]")); got != BuildServerMessage {
			t.Errorf("the deployment that PHP queued: %q", got)
		}
		if got := refusal(u, nil); got != "" {
			t.Errorf("a deployment without a stored configuration: %q", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
