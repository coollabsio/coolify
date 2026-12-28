package migrations

import "context"

func removeDuplicateAdditionalDestinations(ctx context.Context) error {
	return exec(ctx, `
delete from "additional_destinations" as "copy" using "additional_destinations" as "first"
    where "copy"."application_id" = "first"."application_id" and "copy"."server_id" = "first"."server_id"
    and "copy"."standalone_docker_id" = "first"."standalone_docker_id" and "copy"."id" > "first"."id"
`)
}
