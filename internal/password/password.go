// Package password hashes passwords with argon2id.
//
// The cost follows OWASP's low-memory setting (19 MiB, 2 passes), which a small host can
// afford. Each hash carries its own parameters, so they can be raised later without
// invalidating existing passwords.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	memoryKiB  = 19456
	passes     = 2
	threads    = 1
	keyLength  = 32
	saltLength = 16
)

// Hash returns plain as a salted argon2id hash in the standard PHC text format.
func Hash(plain string) string {
	salt := make([]byte, saltLength)
	_, _ = rand.Read(salt) // never fails: crypto/rand aborts the program instead
	key := argon2.IDKey([]byte(plain), salt, passes, memoryKiB, threads, keyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memoryKiB, passes, threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// Verify reports whether plain matches a hash made by Hash. It returns an error only if
// the stored hash is unreadable.
func Verify(stored, plain string) (bool, error) {
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, key
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false, errors.New("stored password is not a supported argon2id hash")
	}
	var memory, time uint32
	var parallel uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &parallel); err != nil {
		return false, fmt.Errorf("stored password parameters: %w", err)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("stored password salt: %w", err)
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("stored password key: %w", err)
	}
	// An empty key would match every password; argon2 panics without a pass or a thread.
	if len(want) != keyLength || time == 0 || parallel == 0 {
		return false, errors.New("stored password hash is malformed")
	}
	got := argon2.IDKey([]byte(plain), salt, time, memory, parallel, keyLength)
	return subtle.ConstantTimeCompare(want, got) == 1, nil
}

// VerifyNothing takes as long as Verify. Call it when there is no account to check, so
// that response time does not reveal which usernames exist.
func VerifyNothing(plain string) {
	argon2.IDKey([]byte(plain), make([]byte, saltLength), passes, memoryKiB, threads, keyLength)
}
