package store

import "testing"

func TestOneOIDCOwner(t *testing.T) {
	db, err := Open(t.TempDir(), "")
	must(t, err)
	defer db.Close()
	results := make(chan bool, 2)
	for _, user := range []string{"one", "two"} {
		go func() {
			ok, err := db.ClaimOwner("https://id.invalid", user)
			if err != nil {
				t.Error(err)
			}
			results <- ok
		}()
	}
	if <-results == <-results {
		t.Fatal("expected exactly one owner")
	}
	for _, user := range []string{"one", "two"} {
		ok, err := db.ClaimOwner("https://different.invalid", user)
		must(t, err)
		if ok {
			t.Fatal("another issuer claimed this account")
		}
	}
}
