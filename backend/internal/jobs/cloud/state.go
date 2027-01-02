package cloud

import (
	"context"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/models"
)

// machine is the cloud server behind a managed server.
type machine struct {
	provider string
	id       any
	status   any // The stored status.
	token    string
}

var columns = map[string][2]sqltext.SQL{
	"hetzner":      {"hetzner_server_id", "hetzner_server_status"},
	"digitalocean": {"digitalocean_droplet_id", "digitalocean_droplet_status"},
	"vultr":        {"vultr_instance_id", "vultr_instance_status"},
	"hostinger":    {"hostinger_virtual_machine_id", "hostinger_virtual_machine_status"},
}

// load returns nil for a server without a cloud server.
func load(ctx context.Context, d *live.Deps, server int64) (*machine, error) {
	var m *machine
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := u.ListTrashed("server", "id", "id=$1", server)
		if err != nil || len(found) == 0 || found[0].Get("cloud_provider_token_id") == nil {
			return err
		}
		record := found[0]
		token, err := models.Load[models.CloudProviderToken](u.Ctx, "id=$1", record.Get("cloud_provider_token_id"))
		if err != nil || token == nil {
			return err
		}
		names, known := columns[token.Provider]
		if !known || !apiwrite.Bool(record.Get(string(names[0]))) {
			return nil
		}
		m = &machine{provider: token.Provider, id: record.Get(string(names[0])), status: record.Get(string(names[1]))}
		if m.token, err = token.Token.Open(u.Crypt); err != nil {
			return errors.New("cannot decrypt the cloud provider token")
		}
		return nil
	})
	return m, err
}

// ask reads the status and the public address at the provider. found is false when the reply is empty.
func (m *machine) ask(ctx context.Context, d *live.Deps) (status any, ip string, found bool, err error) {
	id := apiwrite.Int(m.id)
	var reply *apiwrite.Map
	switch m.provider {
	case "hetzner":
		if reply, err = cloudprovider.NewHetzner(d.HTTP, m.token).Server(ctx, id); err == nil {
			if ip4 := phpvalue.Dig(reply, "public_net.ipv4.ip"); ip4 != nil {
				ip = apiwrite.String(ip4)
			} else {
				ip = cloudprovider.HetznerServerIPv6(apiwrite.String(phpvalue.Dig(reply, "public_net.ipv6.ip")))
			}
			return reply.Get("status"), ip, true, nil
		}
	case "vultr":
		if reply, err = cloudprovider.NewVultr(d.HTTP, m.token).Instance(ctx, apiwrite.String(m.id)); err == nil {
			status = reply.Get("status")
			if reply.Get("power_status") == "stopped" {
				status = "stopped"
			}
			return status, cloudprovider.VultrIP(reply, false, true), true, nil
		}
	case "digitalocean":
		if reply, err = cloudprovider.NewDigitalOcean(d.HTTP, m.token).Droplet(ctx, id); err == nil {
			return reply.Get("status"), cloudprovider.DropletIP(reply, true, true), reply.Len() > 0, nil
		}
	case "hostinger":
		if reply, err = cloudprovider.NewHostinger(d.HTTP, m.token).VirtualMachine(ctx, id); err == nil {
			return reply.Get("state"), cloudprovider.HostingerIP(reply), reply.Len() > 0, nil
		}
	}
	if cloudprovider.StatusOf(err) == 404 && (m.provider == "vultr" || m.provider == "digitalocean") {
		return "deleted", "", true, nil
	}
	return nil, "", false, err
}

// refresh is Server::refreshCloudProviderState(). It returns the status, or nil without a cloud server.
func refresh(ctx context.Context, d *live.Deps, s *serverstate.Server) (any, error) {
	m, err := load(ctx, d, s.ID)
	if err != nil || m == nil {
		return nil, err
	}
	// Another instance manages the cloud server of an archive; keep the stored status.
	if s.IsTransferredAway() {
		return m.status, nil
	}
	status, ip, found, err := m.ask(ctx, d)
	if err != nil {
		return nil, err
	}
	if !found {
		return m.status, nil
	}
	return status, d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		// Query updates, so an old copy of the address is not saved. DigitalOcean and Hostinger always write updated_at.
		if status != m.status || m.provider == "digitalocean" || m.provider == "hostinger" {
			if _, err := u.Tx.ExecContext(ctx, "UPDATE servers SET "+columns[m.provider][1]+" = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL",
				status, u.Now(), s.ID); err != nil {
				return err
			}
		}
		return backfill(ctx, u, s, ip)
	})
}

// backfill is backfillPlaceholderIp(): it replaces only the address of a server that has none yet.
func backfill(ctx context.Context, u *apiwrite.Unit, s *serverstate.Server, ip string) error {
	if strings.TrimSpace(ip) == "" {
		return nil
	}
	ip = remote.NormalizeIP(ip)
	if (&remote.Server{IP: ip}).HasPlaceholderIP() {
		return nil
	}
	result, err := u.Tx.ExecContext(ctx, `UPDATE servers SET ip = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL
		AND (ip IS NULL OR ip IN `+remote.PlaceholderIPs+`)`, ip, u.Now(), s.ID)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	settings, err := u.Load("server_setting", "id=$1", s.Settings.ID)
	if err != nil {
		return err
	}
	s.IP = ip
	s.Settings.HostKey.Valid, s.Settings.HostKey.String = false, ""
	s.PendingHostKey.Valid, s.PendingHostKey.String = false, ""
	// The query update skips the saved hook, which forgets the host key of the old address.
	return u.ForgetHostKey(settings, "address_changed")
}
