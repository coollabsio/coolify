package projects

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"app/internal/api"
)

func TestPatchInput(t *testing.T) {
	const requiredName = `{"message":"Validation failed.","errors":{"name":["The name field is required."]}}`
	for _, tc := range []struct {
		label, query, body, want string
		status                   int
	}{
		{"body wins and missing fields come from query", "?name=Old&description=%20Second%20", `{"name":" \u200bSão 海 "}`, `{"name":"São 海","description":"Second"}`, 200},
		{"null name", "", `{"name":null,"description":null}`, requiredName, 422},
		{"empty name", "", `{"name":""}`, requiredName, 422},
		{"whitespace name", "", `{"name":"  "}`, requiredName, 422},
		{"blank description and omitted name", "", `{"description":"\n\u00a0 "}`, `{"description":null}`, 200},
		{"empty object cannot use query alone", "?name=New", `{}`, `{"message":"Invalid request.","error":"Empty JSON."}`, 400},
		{"trailing JSON", "", `{"name":"New"}{}`, `{"message":"Invalid request.","error":"Invalid JSON."}`, 400},
		{"nonempty list", "", `["name"]`, `{"message":"Validation failed.","errors":[["This field is not allowed."]]}`, 422},
		{"query punctuation is validated", "?description=not;allowed", `{"name":"new"}`, `{"message":"Validation failed.","errors":{"description":["The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &"]}}`, 422},
		{"last query assignment wins", "?name[]=old&name=Latest", `{"description":"value"}`, `{"description":"value","name":"Latest"}`, 200},
		{"unknown fields and short name", "?team_id=10", `{"name":"éa","uuid":null}`, `{"message":"Validation failed.","errors":{"team_id":["This field is not allowed."],"uuid":["This field is not allowed."],"name":["The name must be at least 3 characters."]}}`, 422},
		{"wrong type", "", `{"name":42}`, `{"message":"Validation failed.","errors":{"name":["The name field must be a string.","The name must be at least 3 characters."]}}`, 422},
		{"unicode limit", "", `{"description":"` + strings.Repeat("京", 256) + `"}`, `{"message":"Validation failed.","errors":{"description":["The description may not be greater than 255 characters."]}}`, 422},
		{"forbidden characters", "", `{"name":"bad!","description":"bad#"}`, `{"message":"Validation failed.","errors":{"name":["The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +"],"description":["The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &"]}}`, 422},
	} {
		t.Run(tc.label, func(t *testing.T) {
			req := httptest.NewRequest("PATCH", "/api/v1/projects/test"+tc.query, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			fields, ok := validatePatch(w, req)
			if ok != (tc.status == 200) || w.Code != tc.status {
				t.Fatalf("status %d, ok %t, response %s", w.Code, ok, w.Body.String())
			}
			data := w.Body.Bytes()
			if ok {
				data, _ = json.Marshal(fields)
			}
			var got, want any
			if json.Unmarshal(data, &got) != nil || json.Unmarshal([]byte(tc.want), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s, want %s", data, tc.want)
			}
		})
	}
}

func TestPatchErrorsKeepTheOrderOfPHP(t *testing.T) {
	want := `{"message":"Validation failed.","errors":{"color":["This field is not allowed."],"password":["This field is not allowed."],"team":["This field is not allowed."]}}`
	for range 50 {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PATCH", "/", strings.NewReader(`{"team":1,"password":"x","color":"red"}`))
		req.Header.Set("Content-Type", "application/json")
		if _, ok := validatePatch(w, req); ok || strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("got %s", w.Body)
		}
	}
}

func TestEnvironmentPatchName(t *testing.T) {
	for _, body := range []string{`{"name":""}`, `{"name":"  "}`, `{"name":null}`} {
		req := httptest.NewRequest("PATCH", "/api/v1/projects/test/environments/staging", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		UpdateEnvironment(&api.Context{W: w, R: req})
		const want = `{"message":"Validation failed.","errors":{"name":["The name field is required."]}}`
		if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("%s: got %d %s, want 422 %s", body, w.Code, w.Body.String(), want)
		}
	}
}

func TestEnvironmentPatchWithoutName(t *testing.T) {
	req := httptest.NewRequest("PATCH", "/api/v1/projects/test/environments/staging", strings.NewReader(`{"description":"Updated"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	fields, ok := validateFields(w, req, optionalName, true)
	if !ok || len(fields) != 1 || fields["description"] == nil || *fields["description"] != "Updated" {
		t.Fatalf("description-only update: got %v, response %s", fields, w.Body.String())
	}
}
