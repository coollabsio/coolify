package sqltext

import "testing"

func TestTextOfDataCannotEndANameOrAValue(t *testing.T) {
	for _, test := range []struct{ got, want SQL }{
		{Name("applications"), "applications"},
		{Name("pg_temp.teams"), "pg_temp.teams"},
		{Name("teams WHERE true"), `"teams WHERE true"`},
		{Name("teams\n"), "\"teams\n\""},
		{Name(`teams" --`), `"teams"" --"`},
		{Name(""), `""`},
		{Ident(`order`), `"order"`},
		{Quote(`App\Models\Server`), `'App\Models\Server'`},
		{Quote(`a' OR 'b'='b`), `'a'' OR ''b''=''b'`},
		{"id=" + Param(2) + " LIMIT " + Int(int64(5)), "id=$2 LIMIT 5"},
		{Join(Fields(" id\n name "), ","), "id,name"},
		{Replace("a=$? OR b=$?", "$?", Param(3)), "a=$3 OR b=$3"},
	} {
		if test.got != test.want {
			t.Errorf("got %s, want %s", test.got, test.want)
		}
	}
}
