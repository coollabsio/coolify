package live

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// recordTags names the records in the arguments of a job, for the list of failed jobs: a model as Horizon does it, for example
// App\Models\Server:0, and an ID or UUID with the name of its argument, for example teamId:0. Other arguments can hold
// secrets, so they give no tag.
func recordTags(raw json.RawMessage) []string {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return nil
	}
	var tags []string
	for _, name := range slices.Sorted(maps.Keys(args)) {
		value := args[name]
		var models []json.RawMessage
		if json.Unmarshal(value, &models) != nil {
			models = []json.RawMessage{value}
		}
		for _, model := range models {
			if tag := modelTag(model); tag != "" {
				tags = append(tags, tag)
			}
		}
		if id := recordID(name, value); id != "" {
			tags = append(tags, name+":"+id)
		}
	}
	slices.Sort(tags)
	return slices.Compact(tags)
}

func modelTag(raw json.RawMessage) string {
	var ref struct {
		Model string
		ID    *int64
	}
	if json.Unmarshal(raw, &ref) != nil || ref.Model == "" || ref.ID == nil {
		return ""
	}
	return `App\Models\` + ref.Model + ":" + strconv.FormatInt(*ref.ID, 10)
}

func recordID(name string, raw json.RawMessage) string {
	lower := strings.ToLower(name)
	var id int64
	if strings.HasSuffix(name, "Id") || strings.HasSuffix(lower, "_id") {
		// The chat of a Telegram notification is an address, not a record.
		if name == "chatId" || name == "threadId" || string(raw) == "null" || json.Unmarshal(raw, &id) != nil {
			return ""
		}
		return strconv.FormatInt(id, 10)
	}
	var uuid string
	if !strings.HasSuffix(lower, "uuid") || json.Unmarshal(raw, &uuid) != nil {
		return ""
	}
	return uuid
}
