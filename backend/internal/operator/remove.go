package operator

import (
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

func init() {
	add(Command{Name: "services:delete", Help: "Delete an application, a database, a service or a server", Run: deleteServices})
}

var databaseNames = map[string]string{"postgresql": "PostgreSQL", "mysql": "MySQL", "mariadb": "MariaDB", "mongodb": "MongoDB", "redis": "Redis", "keydb": "KeyDB",
	"dragonfly": "Dragonfly", "clickhouse": "ClickHouse", "influxdb": "InfluxDB", "sqlite": "SQLite"}

func deleteServices(c *Console) error {
	kind, err := c.Select("What service do you want to delete?", []Choice{{"Application", "Application"}, {"Database", "Database"}, {"Service", "Service"}, {"Server", "Server"}})
	if err != nil {
		return err
	}
	kinds := []string{strings.ToLower(kind)}
	if kind == "Database" {
		kinds = apiwrite.Databases
	}
	var choices []Choice
	records := map[string]*apiwrite.Record{}
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		for _, one := range kinds {
			list, err := u.List(one, "id", "true")
			if err != nil {
				return err
			}
			for _, record := range list {
				key, label := fmt.Sprint(record.ID()), record.Text("name")
				if engine, ok := databaseNames[strings.TrimPrefix(one, "standalone_")]; ok {
					key, label = strings.TrimPrefix(one, "standalone_")+"_"+key, label+" ("+engine+")"
				}
				choices, records[key] = append(choices, Choice{key, label}), record
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if len(choices) == 0 {
		c.Line("There are no %ss to delete.", strings.ToLower(kind))
		return nil
	}
	selected, err := c.Multiselect("What "+strings.ToLower(kind)+" do you want to delete?", choices)
	if err != nil {
		return err
	}
	for _, key := range selected {
		record := records[key]
		// PHP prints the whole record, with its passwords.
		c.Line("%s %s (%s)", kind, record.Text("name"), record.UUID())
		if yes, err := c.Confirm("Are you sure you want to delete all selected resources?", true); err != nil || !yes {
			return err
		}
		if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
			if kind == "Server" {
				return u.Delete(record)
			}
			class := strings.TrimPrefix(record.Model.Class, `App\Models\`)
			u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{"resource": handoff.Model(class, record.ID())}})
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
