package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createFluxCertificateTables(ctx context.Context) error {
	if err := schema.Create(ctx, "flux_certificate_authorities", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Integer("version").Unique()
		table.Text("certificate_pem")
		table.Text("private_key_pem")
		table.String("fingerprint").Length(64).Unique()
		table.String("serial_number").Length(40).Unique()
		table.TimestampTZ("valid_from")
		table.TimestampTZ("valid_until")
		table.String("state").Default("active").Index()
		table.Timestamps()
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "flux_certificates", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("certificate_authority_id").References("flux_certificate_authorities").RestrictOnDelete()
		table.Integer("version").Default(1)
		table.Text("certificate_pem")
		table.Text("private_key_pem")
		table.String("fingerprint").Length(64).Unique()
		table.String("serial_number").Length(40).Unique()
		table.JSON("identities")
		table.TimestampTZ("valid_from")
		table.TimestampTZ("valid_until").Index()
		table.String("state").Default("active").Index()
		table.Timestamps()
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "flux_ca_rotations", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("from_certificate_authority_id").References("flux_certificate_authorities")
		table.ForeignID("to_certificate_authority_id").References("flux_certificate_authorities")
		table.String("status").Index()
		table.Integer("dual_bundle_version")
		table.Integer("final_bundle_version").Nullable()
		table.Boolean("switch_forced").Default(false)
		table.Boolean("completion_forced").Default(false)
		table.Text("last_error").Nullable()
		table.BigInteger("started_by").Nullable().References("users").NullOnDelete()
		table.TimestampTZ("switched_at").Nullable()
		table.TimestampTZ("retirement_started_at").Nullable()
		table.TimestampTZ("cancelled_at").Nullable()
		table.TimestampTZ("completed_at").Nullable()
		table.Timestamps()
	})
}
