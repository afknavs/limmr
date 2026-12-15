package hub

// Identity lookup is proportional to the JIDs in the event, not directory size.
// Triggers also cover migration/import SQL and atomic object batches.
func (r *Repo) indexPeople(progress func()) error {
	tx, e := r.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`CREATE TABLE IF NOT EXISTS people_jids(jid TEXT NOT NULL,person_id TEXT NOT NULL,PRIMARY KEY(jid,person_id));
 CREATE INDEX IF NOT EXISTS people_jids_person ON people_jids(person_id);
 CREATE TRIGGER IF NOT EXISTS people_jids_insert AFTER INSERT ON objects WHEN NEW.bucket='people' BEGIN INSERT OR IGNORE INTO people_jids SELECT value,NEW.id FROM json_each(NEW.data,'$.jids') WHERE type='text'; END;
 CREATE TRIGGER IF NOT EXISTS people_jids_update AFTER UPDATE ON objects WHEN NEW.bucket='people' BEGIN DELETE FROM people_jids WHERE person_id=OLD.id; INSERT OR IGNORE INTO people_jids SELECT value,NEW.id FROM json_each(NEW.data,'$.jids') WHERE type='text'; END;
 CREATE TRIGGER IF NOT EXISTS people_jids_delete AFTER DELETE ON objects WHEN OLD.bucket='people' BEGIN DELETE FROM people_jids WHERE person_id=OLD.id; END;`)
	if e != nil {
		return e
	}
	// Keep the backfill atomic while reporting completed, indexed ID ranges.
	rows, e := tx.Query("SELECT id FROM objects WHERE bucket='people' ORDER BY id")
	if e != nil {
		return e
	}
	defer rows.Close()
	var first, last string
	count := 0
	flush := func() error {
		_, err := tx.Exec(`INSERT OR IGNORE INTO people_jids
   SELECT j.value,o.id FROM objects o,json_each(o.data,'$.jids') j
   WHERE o.bucket='people' AND o.id BETWEEN ? AND ? AND j.type='text'`, first, last)
		if err == nil && progress != nil {
			progress()
		}
		return err
	}
	for rows.Next() {
		if e = rows.Scan(&last); e != nil {
			return e
		}
		if count == 0 {
			first = last
		}
		count++
		if count == 100 {
			if e = flush(); e != nil {
				return e
			}
			count = 0
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if count > 0 {
		if e = flush(); e != nil {
			return e
		}
	}
	return tx.Commit()
}
