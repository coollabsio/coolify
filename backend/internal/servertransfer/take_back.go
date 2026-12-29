package servertransfer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apitokens"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// RequestBack is ServerTransferMigrator::requestTransferBack(): it asks the instance that manages the server now to
// send it back. That instance gets a token of the user for this instance, which works for an hour. address is the URL
// at which it reaches this instance.
func RequestBack(c *apiwrite.Call, server *models.Server, user int64, managerURL, managerToken, address string) error {
	u := c.Unit
	if !server.IsTransferredAway() {
		return Problem("Only a server that was transferred to another instance can be transferred back.")
	}
	manager, err := normalizeTarget(u, managerURL, c.AdvancedSettingsURL())
	if err != nil {
		return err
	}
	token, err := normalizeToken(managerToken)
	if err != nil {
		return err
	}
	address = strings.TrimRight(phpvalue.Trim(address), "/")
	if !apiwrite.IsURL(address) {
		return Problem("Enter the URL at which the other instance reaches this instance.")
	}
	secret := apitokens.NewSecret()
	issued, err := models.Create[models.PersonalAccessToken](u.Ctx, apiwrite.M("tokenable_type", `App\Models\User`, "tokenable_id", user, "name", "transfer back "+server.UUID,
		"token", fmt.Sprintf("%x", sha256.Sum256([]byte(secret))), "abilities", []any{"write", "deploy"}, "expires_at", u.Now().Add(time.Hour), "team_id", server.TeamID))
	if err != nil {
		return err
	}
	// The other instance uses the token before it answers. A refusal deletes the token, also when the client is gone.
	if err := u.Detach(); err != nil {
		return err
	}
	if err := askManager(c, manager+"/api/v1/servers/"+url.PathEscape(server.UUID)+"/migrate", manager, token, address, strconv.FormatInt(issued.ID, 10)+"|"+secret); err != nil {
		return errors.Join(err, models.Delete(u.Ctx, issued), u.Commit())
	}
	locked, err := lock(u, server.ID)
	if err != nil {
		return err
	}
	metadata := Metadata(locked)
	transfer := section(metadata, "transfer")
	transfer.Set("transfer_back", apiwrite.M("requested_at", u.Now().Format(isoTime), "from", manager))
	metadata.Set("transfer", transfer)
	return saveMetadata(u, locked, metadata)
}

func askManager(c *apiwrite.Call, address, manager, token, target, targetToken string) error {
	body, err := apiwrite.Encode(apiwrite.M("target_url", target, "target_token", targetToken))
	if err != nil {
		return err
	}
	request := targetRequest("POST", address, token, time.Minute)
	request.Body = body
	response, err := c.HTTP.Do(c.Ctx, request)
	if err != nil {
		if c.Ctx.Err() != nil {
			return c.Ctx.Err()
		}
		if lost, ok := errors.AsType[*outbound.ConnectionError](err); ok {
			return Problem("This instance cannot reach " + remote.Redact(manager, nil, nil) + ": " + remote.Redact(lost.Message, nil, nil))
		}
		return Problem(err.Error())
	}
	if response.Status == 202 {
		return nil
	}
	message := "no details"
	decoded, _ := apiwrite.Decode(response.Body)
	if reply, ok := decoded.(*apiwrite.Map); ok && apiwrite.Bool(reply.Get("message")) {
		if message, err = text(reply.Get("message")); err != nil {
			return err
		}
	}
	message = remote.Redact(message, nil, nil)
	switch response.Status {
	case 401:
		return Problem("The other instance does not accept the API token.")
	case 403:
		return Problem("The API token of the other instance needs root, or read:sensitive and write, from an admin or owner. " + message)
	case 404:
		return Problem("The other instance does not know this server, or does not support transfers. " + message)
	}
	return Problem(fmt.Sprintf("The other instance did not start the transfer back (HTTP %d): %s", response.Status, message))
}

// RestoreAfterTakeBack is ServerTransferClaimer::restoreAfterTakeBack(): this instance owns the parked DNS records again
// where the provider confirms them, and the steps that finish the take back start.
func RestoreAfterTakeBack(u *apiwrite.Unit, id int64) error {
	server, err := models.Load[models.Server](u.Ctx, "id=$1", id)
	if err != nil {
		return err
	}
	if server == nil {
		return Problem("The server was deleted.")
	}
	parked := []int64{}
	for _, value := range phpvalue.ArrayItems(section(Metadata(server), "transfer").Get("parked_dns_record_ids")) {
		parked = append(parked, apiwrite.Int(value))
	}
	records, err := models.List[models.ManagedDnsRecord](u.Ctx, "id", "id=ANY($1)", parked)
	if err != nil {
		return err
	}
	for _, record := range records {
		reclaimed, err := dns.New(u).Reclaim(record)
		if err != nil {
			return err
		}
		if !reclaimed {
			continue
		}
		if err := models.Update(u.Ctx, record, apiwrite.M("owned", true)); err != nil {
			return err
		}
	}
	if server, err = lock(u, id); err != nil {
		return err
	}
	metadata := Metadata(server)
	transfer := section(metadata, "transfer")
	transfer.Delete("parked_dns_record_ids")
	transfer.Set("taken_back_at", u.Now().Format(isoTime))
	metadata.Set("transfer", transfer)
	if err := saveMetadata(u, server, metadata); err != nil {
		return err
	}
	_, err = StartChecklist(u, id)
	return err
}
