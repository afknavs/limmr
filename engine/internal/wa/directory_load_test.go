package wa_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"limmr/internal/dbutil"
	"limmr/internal/model"
	"limmr/internal/testkit"
	"limmr/internal/wa"
)

// Every Repo.Put of a person starts a transaction, even a timestamp-only put.
type directoryDB struct {
	dbutil.Database
	puts, ownerReads, mergeReads int
}

func (d *directoryDB) Begin() (*sql.Tx, error) {
	d.puts++
	return d.Database.Begin()
}
func (d *directoryDB) QueryRow(q string, args ...any) *sql.Row {
	if len(args) == 2 && args[0] == "people" {
		if args[1] == "me" {
			d.ownerReads++
		} else {
			d.mergeReads++
		}
	}
	return d.Database.QueryRow(q, args...)
}
func TestLoadDirectoryWritesOnlyNewOrChangedContacts(t *testing.T) {
	h, p, _ := testkit.Open(t)
	ctx := context.Background()
	home := t.TempDir()
	live, err := wa.NewLive(home, h.Messages, p)
	testkit.Must(t, err)
	device := live.Client.Store
	self := types.NewJID("15550100000", types.DefaultUserServer)
	device.ID = &self
	device.Account = &waAdv.ADVSignedDeviceIdentity{Details: []byte{1}, AccountSignature: make([]byte, 64), AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64)}
	testkit.Must(t, device.Save(ctx))
	var contacts []store.ContactEntry
	for i := range 205 {
		contacts = append(contacts, store.ContactEntry{JID: types.NewJID(fmt.Sprintf("155502%05d", i), types.DefaultUserServer), FullName: fmt.Sprintf("Fixture %d", i)})
	}
	testkit.Must(t, device.Contacts.PutAllContactNames(ctx, contacts))
	testkit.Must(t, live.Close())

	db := &directoryDB{Database: h.Repo.DB}
	h.Repo.DB = db
	for pass, want := range []int{205, 2} {
		db.puts, db.ownerReads, db.mergeReads = 0, 0, 0
		beats := 0
		live, err = wa.NewLiveWithProgress(ctx, home, h.Messages, p, func() { beats++ })
		testkit.Must(t, err)
		if beats < 2 || db.puts != want || db.ownerReads != 1 || db.mergeReads != want {
			t.Errorf("pass %d: %d progress beats, %d person puts (want %d), %d owner reads, %d full PutPerson lookups", pass, beats, db.puts, want, db.ownerReads, db.mergeReads)
		}
		t.Logf("pass %d: %d progress beats, %d full contact merges, %d writes, %d owner reads", pass, beats, db.mergeReads, db.puts, db.ownerReads)
		if pass == 0 {
			testkit.Must(t, live.Client.Store.Contacts.PutContactName(ctx, contacts[0].JID, "", "Renamed fixture"))
			testkit.Must(t, live.Client.Store.Contacts.PutContactName(ctx, types.NewJID("15550300000", types.DefaultUserServer), "", "New fixture"))
		}
		testkit.Must(t, live.Close())
	}
	var person model.Person
	testkit.Must(t, h.Repo.Get("people", model.PersonID(contacts[0].JID.String()), &person))
	if person.Name != "Renamed fixture" || !model.Contains(person.OtherNames, "Fixture 0") {
		t.Fatal("rename or earlier name lost")
	}
}
