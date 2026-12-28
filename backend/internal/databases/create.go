package databases

import (
	"regexp"

	"app/internal/apiwrite"
	"app/models"

	"go.laravel.com/str"
)

var supabaseImage = regexp.MustCompile(`(^|/)supabase/postgres(:|@|$)`)

// Create is create_standalone_<engine>(). fields are the values of the request.
func (e Engine) Create(u *apiwrite.Unit, environment int64, destination *apiwrite.Record, fields *apiwrite.Map) (*apiwrite.Record, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	attributes := apiwrite.M("uuid", uuid, "name", e.Name+"-database-"+uuid)
	if e.image != "" {
		attributes.Set("image", e.image)
	}
	for _, column := range e.secrets {
		attributes.Set(column, str.Random(64))
	}
	attributes.Set("environment_id", environment)
	attributes.Set("destination_id", destination.ID())
	attributes.Set("destination_type", destination.Model.Class)
	// The Redis password is an environment variable, not a column.
	redisPassword := fields.Get("redis_password")
	fields.Delete("redis_password")

	database := u.New(e.kind())
	if err := database.Fill(attributes); err != nil {
		return nil, err
	}
	if err := database.Fill(fields); err != nil {
		return nil, err
	}
	if e.Name == "postgresql" && apiwrite.Blank(fields.Get("postgres_user")) && supabaseImage.MatchString(apiwrite.String(database.Raw("image"))) {
		if err := database.Set("postgres_user", "supabase_admin"); err != nil {
			return nil, err
		}
	}
	if err := u.Save(database); err != nil {
		return nil, err
	}
	if e.Name != "redis" {
		return database, nil
	}
	if redisPassword == nil {
		redisPassword = str.Random(64)
	}
	for _, variable := range [][2]any{{"REDIS_PASSWORD", redisPassword}, {"REDIS_USERNAME", "default"}} {
		if _, err := models.Create[models.EnvironmentVariable](u.Ctx, apiwrite.M("key", variable[0], "value", variable[1],
			"resourceable_type", database.Model.Class, "resourceable_id", database.ID(), "is_shared", false)); err != nil {
			return nil, err
		}
	}
	return database, nil
}

// CreateWithImage is create_standalone_<engine>() with an image, or with the default image for "".
func CreateWithImage(u *apiwrite.Unit, engine string, environment int64, destination *apiwrite.Record, image string) (*apiwrite.Record, error) {
	fields := apiwrite.M()
	if image != "" {
		fields.Set("image", image)
	}
	return EngineNamed(engine).Create(u, environment, destination, fields)
}

// CreateWithDefaults is create_standalone_<engine>() without more fields. kind is for example "postgresql".
func CreateWithDefaults(u *apiwrite.Unit, kind string, environment int64, destination *apiwrite.Record) (*apiwrite.Record, error) {
	return EngineNamed(kind).Create(u, environment, destination, apiwrite.M())
}
