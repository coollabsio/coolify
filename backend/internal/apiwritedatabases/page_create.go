package apiwritedatabases

import (
	"slices"

	"app/internal/apiwrite"
)

// IsEngine tells whether the name is one of DATABASE_TYPES.
func IsEngine(name string) bool {
	return slices.ContainsFunc(engines, func(e engine) bool { return e.name == name })
}

// CreateWithImage is create_standalone_<engine>() with an image, or with the default image for "".
func CreateWithImage(u *apiwrite.Unit, engine string, environment int64, destination *apiwrite.Record, image string) (*apiwrite.Record, error) {
	fields := apiwrite.M()
	if image != "" {
		fields.Set("image", image)
	}
	return engineNamed(engine).create(u, environment, destination, fields)
}
