// Package sbom has the download of the software list of an image scan.
package sbom

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

// softwarePackage is App\Services\ImageScan\Package.
type softwarePackage struct {
	id, name, version, purl string
	licenses                []string
}

// viewed is ResourceScans::find() with the view policy: a resource in a team of the user, in the environment of the URL.
func viewed(c *webauth.Context, u *apiwrite.Unit, kind string) (*resources.Page, error) {
	kinds := []string{kind}
	if kind == "database" {
		kinds = apiwrite.Databases
	}
	for _, model := range kinds {
		record, err := webplace.First(u, model, "id", "uuid=$1", c.Params[kind+"_uuid"])
		if err != nil {
			return nil, err
		}
		if record == nil {
			continue
		}
		team, found, err := resourcepage.TeamOf(u, record.Model.Class, record.ID())
		if err != nil {
			return nil, err
		}
		if !found || c.User.TeamByID(team) == nil {
			break
		}
		if same, err := models.Exists[models.Environment](u.Ctx, "id=$1 AND uuid=$2", record.Raw("environment_id"), c.Params["environment_uuid"]); err != nil || !same {
			return nil, cmp.Or(err, error(webauth.NotFound))
		}
		p, err := resources.OpenModel(c, u, record.Model.Class, record.ID())
		if errors.Is(err, webauth.Forbidden) {
			return nil, webauth.NotFound // The models of PHP hide a record without a grant.
		}
		return p, err
	}
	return nil, webauth.NotFound
}

// currentScan needs the class and the ID of the resource.
func currentScan(class, id sqltext.SQL) sqltext.SQL {
	return ` FROM image_scans s WHERE s.resource_type=` + class + ` AND s.resource_id=` + id + ` AND s.status='completed'
 AND (s.deployment_queue_id IS NULL OR EXISTS(SELECT 1 FROM application_deployment_queues q WHERE q.id=s.deployment_queue_id AND q.pull_request_id=0))`
}

// currentSBOM reads the packages of a scan in ResourceScans::current(). found is false for an older scan.
func currentSBOM(p *resources.Page, uuid string) (image string, packages []softwarePackage, found bool, err error) {
	var raw []byte
	err = p.Unit.Tx.QueryRowContext(p.Unit.Ctx, `SELECT s.image_ref,b.packages FROM image_scans s JOIN image_sboms b ON b.id=s.image_sbom_id AND b.server_id=s.server_id
 WHERE s.uuid=$3 AND s.id IN (SELECT current.id FROM (`+owners+`) o CROSS JOIN LATERAL (`+
		`WITH latest AS (SELECT s.id,s.deployment_queue_id`+currentScan("o.kind", "o.id")+` ORDER BY CASE WHEN s.deployment_queue_id IS NULL THEN 1 WHEN (SELECT status FROM application_deployment_queues WHERE id=s.deployment_queue_id)='finished' THEN 0 ELSE 2 END,
 s.deployment_queue_id DESC,s.scanned_at DESC,s.id DESC LIMIT 1)
 SELECT s.id`+currentScan("o.kind", "o.id")+` AND (s.id=(SELECT id FROM latest) OR s.deployment_queue_id=(SELECT deployment_queue_id FROM latest))`+`) current)`,
		p.Record.Model.Class, p.Record.ID(), uuid).Scan(&image, &raw)
	if webaction.IsMissing(err) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	packages, err = decodePackages(raw)
	return image, packages, true, err
}

// owners are the parts of a service that have scans, or the resource itself.
const owners = `SELECT $1::text kind,$2::bigint id WHERE $1::text<>'App\Models\Service'
 UNION ALL SELECT 'App\Models\ServiceApplication',id FROM service_applications WHERE $1::text='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL
 UNION ALL SELECT 'App\Models\ServiceDatabase',id FROM service_databases WHERE $1::text='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL`

func decodePackages(raw []byte) ([]softwarePackage, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	var packages []softwarePackage
	for _, row := range rows {
		var fields map[string]any
		// A list is an array in PHP too, without the names of the fields.
		if row[0] != '[' && (json.Unmarshal(row, &fields) != nil || fields == nil) {
			continue
		}
		p := softwarePackage{id: apiwrite.String(fields["id"]), name: apiwrite.String(fields["name"]), version: apiwrite.String(fields["version"]), purl: apiwrite.String(fields["purl"])}
		licenses, _ := fields["licenses"].([]any)
		if text, ok := fields["licenses"].(string); ok {
			licenses = []any{text}
		}
		for _, license := range licenses {
			p.licenses = append(p.licenses, apiwrite.String(license))
		}
		packages = append(packages, p)
	}
	return packages, nil
}

func cycloneDX(image string, packages []softwarePackage, now time.Time) inertia.Props {
	components := []inertia.Props{}
	for _, p := range packages {
		component := inertia.P("type", "library", "bom-ref", "package-"+p.id, "name", p.name)
		if p.version != "" {
			component = component.With("version", p.version)
		}
		if p.purl != "" {
			component = component.With("purl", p.purl)
		}
		if len(p.licenses) > 0 {
			var licenses []inertia.Props
			for _, license := range p.licenses {
				licenses = append(licenses, inertia.P("license", inertia.P("name", license)))
			}
			component = component.With("licenses", licenses)
		}
		components = append(components, component)
	}
	return inertia.P("bomFormat", "CycloneDX", "specVersion", "1.6", "serialNumber", "urn:uuid:"+phpvalue.UUID(), "version", 1,
		"metadata", inertia.P("timestamp", now.UTC().Format(time.RFC3339), "tools", inertia.P("components", []any{inertia.P("type", "application", "name", "Coolify")}),
			"component", inertia.P("type", "container", "bom-ref", "image", "name", image)), "components", components)
}

var plainLicense = regexp.MustCompile(`\A[A-Za-z0-9.+-]{1,64}\z`)

func licenseExpression(licenses []string) string {
	var unique []string
	for _, license := range licenses {
		if !plainLicense.MatchString(license) {
			return "NOASSERTION"
		}
		if !slices.Contains(unique, license) {
			unique = append(unique, license)
		}
	}
	return cmp.Or(strings.Join(unique, " AND "), "NOASSERTION")
}

func spdx(image string, list []softwarePackage, now time.Time) inertia.Props {
	packages, relations := []inertia.Props{}, []inertia.Props{}
	for i, p := range list {
		id := "SPDXRef-Package-" + strconv.Itoa(i+1)
		entry := inertia.P("name", p.name, "SPDXID", id)
		if p.version != "" {
			entry = entry.With("versionInfo", p.version)
		}
		entry = append(entry, inertia.P("downloadLocation", "NOASSERTION", "filesAnalyzed", false, "licenseConcluded", "NOASSERTION",
			"licenseDeclared", licenseExpression(p.licenses), "copyrightText", "NOASSERTION")...)
		if p.purl != "" {
			entry = entry.With("externalRefs", []any{inertia.P("referenceCategory", "PACKAGE-MANAGER", "referenceType", "purl", "referenceLocator", p.purl)})
		}
		packages = append(packages, entry)
		relations = append(relations, inertia.P("spdxElementId", "SPDXRef-DOCUMENT", "relationshipType", "DESCRIBES", "relatedSpdxElement", id))
	}
	return inertia.P("spdxVersion", "SPDX-2.3", "dataLicense", "CC0-1.0", "SPDXID", "SPDXRef-DOCUMENT", "name", image,
		"documentNamespace", "https://coolify.io/spdx/"+phpvalue.UUID(), "creationInfo", inertia.P("created", now.UTC().Format(time.RFC3339), "creators", []string{"Tool: Coolify"}),
		"packages", packages, "relationships", relations)
}

// prettyJSON is json_encode() with JSON_PRETTY_PRINT and JSON_UNESCAPED_SLASHES.
var plainHTML = strings.NewReplacer(`\\`, `\\`, `\u003c`, "<", `\u003e`, ">", `\u0026`, "&")

func prettyJSON(value any) ([]byte, error) {
	var compact, pretty bytes.Buffer
	encoder := json.NewEncoder(&compact)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	// The props escape HTML by themselves.
	text := plainHTML.Replace(strings.TrimSpace(compact.String()))
	if err := json.Indent(&pretty, []byte(text), "", "    "); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, char := range pretty.String() {
		switch {
		case char < 0x80:
			out.WriteRune(char)
		case char > 0xffff:
			high, low := utf16.EncodeRune(char)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, char)
		}
	}
	return out.Bytes(), nil
}

// Download is ImageScanSbomController.
func Download(kind string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		format := map[string]func(string, []softwarePackage, time.Time) inertia.Props{"cyclonedx": cycloneDX, "spdx": spdx}[c.Params["format"]]
		if format == nil {
			return nil, webauth.NotFound
		}
		var body []byte
		var name string
		err := c.Write(func(u *apiwrite.Unit) error {
			p, err := viewed(c, u, kind)
			if err != nil {
				return err
			}
			image, packages, found, err := currentSBOM(p, c.Params["scan_uuid"])
			if err != nil {
				return err
			}
			if !found {
				return webauth.NotFound
			}
			name = cmp.Or(php.Slug(p.Record.Text("name")+"-"+image), "image")
			body, err = prettyJSON(format(image, packages, c.App.Now()))
			return err
		})
		if err != nil {
			return nil, err
		}
		extension := map[string]string{"cyclonedx": "cdx.json", "spdx": "spdx.json"}[c.Params["format"]]
		response, err := c.JSON(http.StatusOK, nil)
		if err != nil {
			return nil, err
		}
		response.Body = body
		response.Header.Set("Content-Disposition", `attachment; filename="`+name+"-sbom."+extension+`"`)
		return response, nil
	}
}
