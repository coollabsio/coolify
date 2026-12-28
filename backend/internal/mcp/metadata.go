package mcp

import (
	_ "embed"
	"sync"

	"app/internal/apiwrite"
)

// server.json is the source of the tools, prompts, resources and recipes of the MCP server. Edit it by hand. A tool
// without "rest" also needs a handler in tools. While PHP has an MCP server too,
// tests/Feature/LaravelGoMcpMetadataTest.php fails when the two differ. Name a tool that only Go has in that test.
//
//go:embed server.json
var serverJSON []byte

// definition is one MCP tool.
type definition struct {
	name, summary string
	fields        fields // The entry of tools/list. A REST tool gets its inputSchema from schema().
	teamLevel     bool   // Hidden from a token or member that does not see the whole team.
	serverScope   bool   // Visible with server grants even so.
	readOnly      bool
	rest          *restTool
}

type serverDef struct {
	server, instructions, capabilities any
	cacheable                          map[string]bool
	defaultPage, maxPage               int64
	prompts, resources, templates      []any
	sensitive                          map[string]bool
	recipes                            fields
	startHere                          []any
	tools                              []*definition
}

var meta = sync.OnceValue(func() *serverDef {
	raw, err := apiwrite.Decode(serverJSON)
	if err != nil {
		panic(err)
	}
	all := raw.(fields)
	out := &serverDef{
		server: all.Get("server"), instructions: all.Get("instructions"), capabilities: all.Get("capabilities"),
		cacheable: set(all.Get("cacheable")), defaultPage: apiwrite.Int(all.Get("default_page")), maxPage: apiwrite.Int(all.Get("max_page")),
		prompts: all.Get("prompts").([]any), resources: all.Get("resources").([]any), templates: all.Get("templates").([]any),
		sensitive: set(all.Get("sensitive_keys")), recipes: all.Child("recipes"), startHere: all.Get("start_here").([]any),
	}
	for _, item := range all.Get("tools").([]any) {
		entry := item.(fields)
		tool := &definition{fields: entry.Child("definition"), teamLevel: entry.Get("team_level") == true, serverScope: entry.Get("server_scope") == true}
		tool.name = apiwrite.String(tool.fields.Get("name"))
		tool.readOnly = tool.fields.Child("annotations").Get("readOnlyHint") == true
		tool.summary = summary(apiwrite.String(tool.fields.Get("description")))
		if schema := tool.fields.Child("inputSchema"); schema != nil && schema.Child("properties").Len() == 0 {
			schema.Set("properties", emptyObject)
		}
		if rest := entry.Child("rest"); rest != nil {
			tool.rest = newRestTool(tool.name, rest)
		}
		out.tools = append(out.tools, tool)
	}
	return out
})

func set(list any) map[string]bool {
	out := map[string]bool{}
	for _, item := range list.([]any) {
		out[apiwrite.String(item)] = true
	}
	return out
}
