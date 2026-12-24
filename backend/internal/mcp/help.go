package mcp

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

func init() { register("coolify_help", "read", help) }

func help(c *call) (*response, error) {
	visible := slices.DeleteFunc(slices.Clone(c.actorTools()), func(t *definition) bool { return !c.visible(t) })
	recipes := meta().recipes
	if value := c.args.Get("topic"); value != nil {
		topic, _ := value.(string)
		recipe := recipes.Child(topic)
		if recipe == nil {
			return c.fail("Unknown topic. Use: " + strings.Join(recipes.Keys(), ", ") + ".")
		}
		steps := []any{}
		for _, item := range recipe.Get("steps").([]any) {
			step := m()
			for _, key := range item.(fields).Keys() {
				step.Set(key, item.(fields).Get(key))
			}
			step.Set("available", c.stepAvailable(step, visible))
			steps = append(steps, step)
		}
		return c.success(c.respond(m("topic", topic, "description", recipe.Get("description"), "steps", steps, "notes",
			[]string{"Steps with available=false need more token abilities.", "Ask the user before every action that needs confirm=true."}), nil, nil))
	}
	if value := c.args.Get("search"); value != nil {
		search, _ := value.(string)
		needle := strings.ToLower(phpvalue.Trim(search))
		if needle == "" {
			return c.fail("search must be a non-empty string when provided.")
		}
		visible = slices.DeleteFunc(visible, func(t *definition) bool {
			return !strings.Contains(t.name, needle) && !strings.Contains(strings.ToLower(t.summary), needle)
		})
	}
	start, read, change, topics := []any{}, m(), m(), m()
	for _, name := range meta().startHere {
		if slices.ContainsFunc(visible, func(t *definition) bool { return t.name == name }) {
			start = append(start, name)
		}
	}
	for _, t := range visible {
		text := strings.TrimRight(t.summary, ".") + "."
		if short := phpvalue.Limit(text, 140); short != text {
			text = short + "..."
		}
		if t.readOnly {
			read.Set(t.name, text)
		} else {
			change.Set(t.name, text)
		}
	}
	for _, name := range recipes.Keys() {
		topics.Set(name, recipes.Child(name).Get("description"))
	}
	return c.success(c.respond(m("start_here", start, "read_tools", read, "change_tools", change, "recipes", topics, "workflow", []string{
		"Resolve a UUID with search_resources or list_*, then get_* for details.",
		"Debug with list_deployments / get_deployment before get_logs.",
		"Change tools use the same validation and permissions as the REST API.",
		"Ask the user before every action that needs confirm=true.",
		"Call coolify_help with topic=<recipe> for step-by-step guides.",
	}), nil, nil))
}

func (c *call) stepAvailable(step fields, visible []*definition) bool {
	i := slices.IndexFunc(visible, func(t *definition) bool { return t.name == step.Get("tool") })
	if i < 0 {
		return false
	}
	if step.Get("action") == nil {
		return true
	}
	if visible[i].rest == nil {
		return false
	}
	_, names := visible[i].rest.available(c)
	return slices.Contains(names, apiwrite.String(step.Get("action")))
}
