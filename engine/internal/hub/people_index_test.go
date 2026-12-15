package hub

import (
	"path/filepath"
	"testing"
)

func TestPeopleIndexProgressBackfillsEveryAlias(t *testing.T) {
	r, err := OpenBase(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, err = r.DB.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<205)
 INSERT INTO objects SELECT 'people',printf('fixture-%03d',i),
 json_object('jids',json_array(printf('contact-%d',i),printf('alias-%d',i))) FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		beats := 0
		if err := r.indexPeople(func() { beats++ }); err != nil {
			t.Fatal(err)
		}
		var aliases int
		if err := r.DB.QueryRow("SELECT count(*) FROM people_jids").Scan(&aliases); err != nil {
			t.Fatal(err)
		}
		if beats != 3 || aliases != 410 {
			t.Fatalf("got %d batches and %d aliases", beats, aliases)
		}
	}
}
