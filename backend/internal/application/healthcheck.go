package application

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

var (
	dockerfileBreak  = regexp.MustCompile(`\r\n|[\n\v\f\r]`)
	escapeDirective  = regexp.MustCompile(`(?im)\A(?:[ \t]*#[ \t]*[a-z]+[ \t]*=[^\r\n]*(?:\r\n|[\n\v\f\r]))*?[ \t]*#[ \t]*escape[ \t]*=[ \t]*([\\` + "`" + `])[ \t]*$`)
	fromInstruction  = regexp.MustCompile(`(?i)^FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+(\S+))?`)
	checkInstruction = regexp.MustCompile(`(?i)^HEALTHCHECK(\s|$)`)
	noCheck          = regexp.MustCompile(`(?i)^HEALTHCHECK(?:\s+--\S+)*\s+NONE$`)
	checkFlags       = regexp.MustCompile(`(?i)^HEALTHCHECK((?:\s+--[a-z-]+=(?:"[^"]*"|'[^']*'|\S+))*)`)
	checkFlag        = regexp.MustCompile(`(?i)--([a-z-]+)=("[^"]*"|'[^']*'|\S+)`)
	retryCount       = regexp.MustCompile(`^\+?\d{1,9}$`)
	digits           = regexp.MustCompile(`^\d+$`)
	durationPart     = regexp.MustCompile(`(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h)`)
	unitSeconds      = map[string]float64{"ns": 1e-9, "us": 1e-6, "µs": 1e-6, "μs": 1e-6, "ms": 1e-3, "s": 1, "m": 60, "h": 3600}
)

// ReadHealthcheck is Application::parseHealthcheckFromDockerfile(). It saves
// the application when the Dockerfile changes its health check.
func ReadHealthcheck(u *apiwrite.Unit, app *apiwrite.Record, dockerfile string, isInit bool) error {
	instruction := healthcheckInstruction(dockerfile, app.Text("dockerfile_target_build"))
	var fields *apiwrite.Map
	switch {
	case instruction == "" && apiwrite.Bool(app.Get("custom_healthcheck_found")):
		fields = apiwrite.M("custom_healthcheck_found", false, "health_check_interval", 5, "health_check_timeout", 5, "health_check_retries", 10, "health_check_start_period", 5)
	case instruction != "" && (isInit || app.Get("health_check_enabled") == false):
		fields = healthcheckOptions(instruction)
		fields.Set("custom_healthcheck_found", true)
	default:
		return nil
	}
	if err := app.Fill(fields); err != nil {
		return err
	}
	return u.Save(app)
}

type buildStage struct{ name, parent, healthcheck string }

// healthcheckInstruction is dockerfileHealthcheckInstruction(). "" tells that no
// HEALTHCHECK applies to the target stage.
func healthcheckInstruction(dockerfile, target string) string {
	escape := `\`
	if match := escapeDirective.FindStringSubmatch(dockerfile); match != nil {
		escape = match[1]
	}
	var instructions []string
	current := ""
	for _, line := range dockerfileBreak.Split(dockerfile, -1) {
		line = phpvalue.StrTrim(line)
		if line == "" || line[0] == '#' {
			continue
		}
		line, continues := strings.CutSuffix(line, escape)
		current = phpvalue.StrTrim(current + " " + line)
		if !continues {
			instructions = append(instructions, current)
			current = ""
		}
	}
	if current != "" {
		instructions = append(instructions, current)
	}

	var stages []buildStage
	for _, instruction := range instructions {
		if match := fromInstruction.FindStringSubmatch(instruction); match != nil {
			stages = append(stages, buildStage{name: strings.ToLower(match[2]), parent: strings.ToLower(match[1])})
		} else if len(stages) > 0 && checkInstruction.MatchString(instruction) {
			stages[len(stages)-1].healthcheck = instruction
		}
	}
	last := func(stages []buildStage, name string) int {
		for i, stage := range slices.Backward(stages) {
			if stage.name != "" && stage.name == name {
				return i
			}
		}
		return -1
	}
	index := len(stages) - 1
	if !apiwrite.Blank(target) {
		index = last(stages, strings.ToLower(phpvalue.StrTrim(target)))
	}
	for index >= 0 {
		stage := stages[index]
		if noCheck.MatchString(stage.healthcheck) {
			return ""
		}
		if stage.healthcheck != "" {
			return stage.healthcheck
		}
		index = last(stages[:index], stage.parent)
	}
	return ""
}

// healthcheckOptions is dockerfileHealthcheckOptions() as columns, without the
// options that are missing or not valid.
func healthcheckOptions(instruction string) *apiwrite.Map {
	values := map[string]string{}
	for _, match := range checkFlag.FindAllStringSubmatch(checkFlags.FindStringSubmatch(instruction)[1], -1) {
		value := match[2]
		if n := len(value); n > 1 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
			value = value[1 : n-1]
		}
		values[match[1]] = value
	}
	fields := apiwrite.M()
	add := func(name string, value, zero int64, ok bool) {
		if value == 0 {
			value = zero
		}
		if ok {
			fields.Set("health_check_"+name, value)
		}
	}
	interval, ok := durationSeconds(values["interval"])
	add("interval", interval, 30, ok)
	timeout, ok := durationSeconds(values["timeout"])
	add("timeout", timeout, 30, ok)
	period, ok := durationSeconds(values["start-period"])
	add("start_period", period, 0, ok)
	retries, _ := strconv.ParseInt(values["retries"], 10, 64)
	add("retries", retries, 3, retryCount.MatchString(values["retries"]))
	return fields
}

// durationSeconds is parseDockerfileInterval().
func durationSeconds(duration string) (int64, bool) {
	duration = strings.TrimPrefix(duration, "+")
	if digits.MatchString(duration) {
		seconds, err := strconv.ParseInt(duration, 10, 32)
		return seconds, err == nil
	}
	parts := durationPart.FindAllStringSubmatch(duration, -1)
	joined, seconds := "", 0.0
	for _, part := range parts {
		value, _ := strconv.ParseFloat(part[1], 64)
		joined += part[0]
		seconds += value * unitSeconds[part[2]]
	}
	if joined == "" || joined != duration {
		return 0, false
	}
	if seconds > 0 && seconds < 1 {
		return 1, true
	}
	// 0.3m gives 17.999...
	seconds = math.Floor(math.Round(seconds*1e6) / 1e6)
	return int64(min(seconds, math.MaxInt32)), seconds <= math.MaxInt32
}
