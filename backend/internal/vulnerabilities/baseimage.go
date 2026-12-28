package vulnerabilities

import (
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

const maxStages = 100

var (
	anyLineBreak     = regexp.MustCompile(`\r\n|\n|\r`)
	heredoc          = regexp.MustCompile(`<<-?(?:"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)'|([A-Za-z_][A-Za-z0-9_]*))`)
	parserDirective  = regexp.MustCompile(`\A#[\s\v]*([A-Za-z]+)[\s\v]*=[\s\v]*([^\s\v]+)[\s\v]*\z`)
	instructionSpace = regexp.MustCompile(`[\s\v]+`)
)

type buildStage struct{ name, image string }

// BaseImage is DockerfileBaseImage::finalStage(): the image of the stage that a build produces, "" when it is scratch,
// depends on a build argument, or is not valid.
func BaseImage(dockerfile, target string) string {
	stages := buildStages(dockerfile)
	index := len(stages) - 1
	if !php.Blank(target) {
		index = -1
		wanted := phpvalue.ASCIILower(phpvalue.Trim(target))
		for i, stage := range stages {
			if stage.name == wanted {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return ""
	}
	for {
		if strings.Contains(stages[index].image, "$") {
			return ""
		}
		parent := index - 1
		for ; parent >= 0 && (stages[parent].name == "" || stages[parent].name != phpvalue.ASCIILower(stages[index].image)); parent-- {
		}
		if parent < 0 {
			break
		}
		index = parent
	}
	image := stages[index].image
	if _, err := parseImage(image); err != nil || phpvalue.ASCIILower(image) == "scratch" {
		return ""
	}
	return image
}

func buildStages(dockerfile string) (stages []buildStage) {
	lines := anyLineBreak.Split(dockerfile, -1)
	escape := escapeCharacter(lines)
	instruction := ""
	var heredocs []string // The ends of the documents that follow the last instruction.
	finish := func() {
		parts := strings.Fields(instructionSpace.ReplaceAllString(instruction, " "))
		text := instruction
		instruction = ""
		if len(parts) == 0 {
			return
		}
		if phpvalue.ASCIIUpper(parts[0]) != "FROM" {
			for _, match := range heredoc.FindAllStringSubmatch(text, -1) {
				heredocs = append(heredocs, match[1]+match[2]+match[3])
			}
			return
		}
		var arguments []string
		for _, part := range parts[1:] {
			if !strings.HasPrefix(part, "--") {
				arguments = append(arguments, part)
			}
		}
		if len(arguments) == 0 {
			return
		}
		stage := buildStage{image: arguments[0]}
		if len(arguments) >= 3 && phpvalue.ASCIILower(arguments[1]) == "as" {
			stage.name = phpvalue.ASCIILower(arguments[2])
		}
		stages = append(stages, stage)
	}
	for _, line := range lines {
		line = phpvalue.Trim(line)
		if len(heredocs) > 0 {
			if line == heredocs[0] {
				heredocs = heredocs[1:]
			}
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		if before, continues := strings.CutSuffix(line, escape); continues {
			instruction += before + " "
			continue
		}
		instruction += line
		finish()
	}
	finish()
	return stages[:min(len(stages), maxStages)]
}

// escapeCharacter reads the "# escape=" directive, which comes before any other line.
func escapeCharacter(lines []string) string {
	for _, line := range lines {
		match := parserDirective.FindStringSubmatch(phpvalue.Trim(line))
		if match == nil {
			break
		}
		if phpvalue.ASCIILower(match[1]) == "escape" && (match[2] == `\` || match[2] == "`") {
			return match[2]
		}
	}
	return `\`
}
