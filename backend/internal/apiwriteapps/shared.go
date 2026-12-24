package apiwriteapps

import "app/internal/apiwrite"

// SharedRules is sharedDataApplications(), for the plan of coolify.json.
func SharedRules() []apiwrite.FieldRules { return sharedRules(nil) }
