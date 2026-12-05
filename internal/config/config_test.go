package config

import "testing"

func TestCheckJWTSecret(t *testing.T) {
	cases := map[string]bool{ // секрет → чи прийнятний
		"change-me-in-production":                        false,
		"change-me-in-production-32chars":                false,
		"your-super-secret-jwt-key-change-in-production": false,
		"change_this_to_random_string_min_32_chars":      false,
		"short-but-random-9f8e7d":                        false,
		"3f9c2a7b8e1d4f6a0c5b9e2d7a1f4c8b":               true,
	}
	for secret, ok := range cases {
		err := (&Config{JWTSecret: secret}).CheckJWTSecret()
		if (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", secret, err, ok)
		}
	}
}
