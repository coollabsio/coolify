package application

import (
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// ReadImageHealthcheck is parseHealthcheckFromImage(). inspected is .Config.Healthcheck of the container, with durations in nanoseconds.
func ReadImageHealthcheck(u *apiwrite.Unit, app *apiwrite.Record, inspected string) error {
	check, _ := php.DecodeJSON(phpvalue.Trim(inspected)).(*php.Array)
	var test *php.Array
	if check != nil {
		test = check.Array("Test")
	}
	var fields *apiwrite.Map
	switch {
	case test.Len() > 0 && phpvalue.ASCIIUpper(php.String(test.Get(0))) != "NONE":
		seconds := func(key string, missing int) int {
			if value := php.Int(check.Get(key)); value > 0 {
				return max(1, value/1_000_000_000)
			}
			return missing
		}
		retries := php.Int(check.Get("Retries"))
		if retries <= 0 {
			retries = 3
		}
		fields = apiwrite.M("health_check_interval", seconds("Interval", 30), "health_check_timeout", seconds("Timeout", 30),
			"health_check_start_period", seconds("StartPeriod", 0), "health_check_retries", retries, "custom_healthcheck_found", true)
	case apiwrite.Bool(app.Get("custom_healthcheck_found")):
		fields = apiwrite.M("custom_healthcheck_found", false, "health_check_interval", 5, "health_check_timeout", 5, "health_check_retries", 10, "health_check_start_period", 5)
	default:
		return nil
	}
	if err := app.Fill(fields); err != nil {
		return err
	}
	return u.Save(app)
}
