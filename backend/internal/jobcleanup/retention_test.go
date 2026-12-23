package jobcleanup

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"testing"
)

func TestBackupRetentionMatchesPHP(t *testing.T) {
	// Newer IDs win timestamp ties. An inactive database has no protected newest backup.
	s := Schedule{Active: []string{"a", "b"}}
	for _, row := range []struct {
		id   int64
		name string
		age  int
	}{
		{9, "a", 0}, {8, "a", 0}, {7, "retired", 1}, {6, "a", 2}, {5, "b", 8}, {4, "b", 10}, {3, "b", 11},
	} {
		s.Executions = append(s.Executions, Execution{ID: row.id, Database: row.name, Created: now.AddDate(0, 0, -row.age), Size: 1 << 30, Filename: "fixture"})
	}
	for _, tc := range []struct {
		limit    Retention
		expected []int64
	}{
		{Retention{Amount: 2}, []int64{3, 6, 7}},
		{Retention{Days: 2}, []int64{3}},
		{Retention{MaxGB: 2}, []int64{3, 4, 6}},
		{Retention{MaxGB: 1.5, Days: 1, Amount: 3}, []int64{3, 4, 6, 7}},
		{Retention{}, nil},
	} {
		var rows []*Execution
		for i := len(s.Executions) - 1; i >= 0; i-- {
			rows = append(rows, &s.Executions[i])
		}
		var ids []int64
		for _, e := range s.outside(rows, tc.limit) {
			ids = append(ids, e.ID)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, tc.expected) {
			t.Fatalf("limit %+v: %v", tc.limit, ids)
		}
		if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
			continue
		}
		s.Local = tc.limit
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("php", "-r", `
require 'vendor/autoload.php';
$input = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);
$rows = collect($input['executions'])->map(fn ($row) => (new App\Models\ScheduledDatabaseBackupExecution)
    ->setDateFormat('Y-m-d H:i:s')->setRawAttributes($row));
$limit = $input['local'];
echo backupExecutionsOutsideRetention($rows, $limit['amount'], $limit['days'], $limit['max_gb'], $input['active_databases'])
    ->pluck('id')->sort()->values()->toJson();
`)
		cmd.Dir = "../../.."
		cmd.Stdin = bytes.NewReader(data)
		result, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var php []int64
		if json.Unmarshal(result, &php) != nil || !slices.Equal(ids, php) {
			t.Fatal("PHP and Go disagree on backup retention", tc.limit)
		}
	}
}

func TestIndependentLocalAndReplicaRetention(t *testing.T) {
	s := Schedule{Enabled: true, DisableLocal: true, SaveS3: true, Local: Retention{Amount: 1}, S3: Retention{Amount: 1}, MissingStores: []int64{9}, FailedStores: []int64{6}}
	for i, stores := range [][]int64{{5, 6}, {5, 6, 7, 9}, nil, {5}} {
		s.Executions = append(s.Executions, Execution{ID: int64(i + 1), Created: now.AddDate(0, 0, -i), Filename: "fixture", Copies: stores, Status: "success"})
	}
	s.Retain()
	if len(s.Executions) != 3 || s.Executions[0].LocalDeleted || !s.Executions[1].LocalDeleted || !slices.Equal(s.Executions[1].Copies, []int64{6, 7}) || s.Executions[2].LocalDeleted || s.Executions[2].ID != 3 {
		t.Fatal("lost an unreplicated file or independent S3 copy", s.Executions)
	}
}
