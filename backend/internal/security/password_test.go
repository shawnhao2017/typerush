package security

import "testing"

func TestPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("a long example passphrase", DefaultPasswordParams())
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyPassword("a long example passphrase", hash)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected password to verify")
	}
	ok, err = VerifyPassword("not the password", hash)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected incorrect password to fail")
	}
}
