package index

import "testing"

func TestSettings(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	for _, step := range []struct{ set, want string }{{"a", "a"}, {"b", "b"}, {"", ""}} {
		if err := SetSetting(ctx, db, "host_pin", step.set); err != nil {
			t.Fatal(err)
		}
		if got, err := Setting(ctx, db, "host_pin"); err != nil || got != step.want {
			t.Errorf("after setting %q: %q, %v; want %q", step.set, got, err, step.want)
		}
	}
	if got, err := Setting(ctx, db, "never_set"); err != nil || got != "" {
		t.Errorf("unset key = %q, %v", got, err)
	}
}
