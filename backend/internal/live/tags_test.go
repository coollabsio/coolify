package live

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestTagsNameTheRecordsAndNoOtherArgument(t *testing.T) {
	for args, want := range map[string][]string{
		`{"server":{"model":"Server","id":0},"output":"secret"}`:                       {`App\Models\Server:0`},
		`{"servers":[{"model":"Server","id":2},{"model":"Server","id":1}]}`:            {`App\Models\Server:1`, `App\Models\Server:2`},
		`{"teamId":0,"application_deployment_queue_id":7,"deploymentUuid":"abc"}`:      {"application_deployment_queue_id:7", "deploymentUuid:abc", "teamId:0"},
		`{"teamId":null,"serverUuid":null,"token":"secret","chatId":5,"data":{"a":1}}`: nil,
		`[]`: nil,
		``:   nil,
	} {
		if got := recordTags(json.RawMessage(args)); !slices.Equal(got, want) {
			t.Errorf("%s: %q, not %q", args, got, want)
		}
	}
}
