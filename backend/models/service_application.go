package models

import "time"

// ServiceApplication is a row of service_applications.
type ServiceApplication struct {
	ServicePartColumns
	FQDN                       *string    `db:"fqdn" json:"fqdn"`
	ServiceID                  int64      `db:"service_id" json:"service_id"`
	RequiredFQDN               bool       `db:"required_fqdn" json:"required_fqdn"`
	NoindexDomains             *JSON      `db:"noindex_domains" json:"noindex_domains"`
	DomainDNSStatuses          *JSON      `db:"domain_dns_statuses" json:"-"`
	Redirect                   string     `db:"redirect" json:"redirect"`
	IsForceHTTPSEnabled        bool       `db:"is_force_https_enabled" json:"is_force_https_enabled"`
	RestartCount               int64      `db:"restart_count" json:"restart_count"`
	MaxRestartCount            int64      `db:"max_restart_count" json:"max_restart_count"`
	RestartLimitReached        bool       `db:"restart_limit_reached" json:"restart_limit_reached"`
	LastRestartAt              *time.Time `db:"last_restart_at" json:"last_restart_at"`
	LastRestartType            *string    `db:"last_restart_type" json:"last_restart_type"`
	DomainPortOverrides        *JSON      `db:"domain_port_overrides" json:"-"`
	TraefikCertificateResolver *string    `db:"traefik_certificate_resolver" json:"traefik_certificate_resolver"`
	IsPermanentRedirectEnabled bool       `db:"is_permanent_redirect_enabled" json:"is_permanent_redirect_enabled"`
	DomainEndpoints            *JSON      `db:"domain_endpoints" json:"-"`
	IsDomainRemoved            bool       `db:"is_domain_removed" json:"is_domain_removed"`
}

func (ServiceApplication) TableName() string  { return "service_applications" }
func (ServiceApplication) RecordKind() string { return "service_application" }
func (ServiceApplication) softDeletes()       {}
