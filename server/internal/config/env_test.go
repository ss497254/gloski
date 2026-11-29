package config

import "testing"

func TestEnvBoolAcceptsCommonSpellings(t *testing.T) {
	for _, raw := range []string{"true", "True", "TRUE", "yes", "YES", "on", "On", "1", "t"} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv("GLOSKI_TEST_BOOL", raw)
			value := false
			envBool("GLOSKI_TEST_BOOL", &value)
			if !value {
				t.Fatalf("%q was read as false", raw)
			}
		})
	}
	for _, raw := range []string{"false", "False", "no", "off", "0", "f"} {
		t.Setenv("GLOSKI_TEST_BOOL", raw)
		value := true
		envBool("GLOSKI_TEST_BOOL", &value)
		if value {
			t.Fatalf("%q was read as true", raw)
		}
	}

	// An unknown value must leave the previous value alone, not force false.
	t.Setenv("GLOSKI_TEST_BOOL", "maybe")
	value := true
	envBool("GLOSKI_TEST_BOOL", &value)
	if !value {
		t.Fatal("an invalid boolean silently became false")
	}
}
