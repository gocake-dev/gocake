package authentication

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// PasswordHasher hashes and checks passwords, the plugin's
// PasswordHasherInterface.
type PasswordHasher interface {
	// Hash returns the hash of password to store.
	Hash(password string) (string, error)
	// Check reports whether password matches the stored hash.
	Check(password, hash string) bool
	// NeedsRehash reports whether hash was made with other settings than
	// the hasher's, so that it should be replaced after a login.
	NeedsRehash(hash string) bool
}

// ErrPasswordTooLong is returned by DefaultPasswordHasher.Hash for a
// password over bcrypt's 72 bytes, which bcrypt would silently ignore.
var ErrPasswordTooLong = errors.New("password is longer than 72 bytes")

// DefaultPasswordHasher hashes with bcrypt, the plugin's
// DefaultPasswordHasher with PHP's PASSWORD_DEFAULT. The zero value uses
// cost 10, PHP's default; NewDefaultPasswordHasher sets another. (PHP's
// hashType option has one choice here: PHP's PASSWORD_DEFAULT is
// bcrypt.)
type DefaultPasswordHasher struct {
	cost int
}

// ErrInvalidCost is returned by NewDefaultPasswordHasher for a cost
// outside bcrypt's range.
var ErrInvalidCost = fmt.Errorf("bcrypt cost must be between %d and %d", bcrypt.MinCost, bcrypt.MaxCost)

// NewDefaultPasswordHasher returns a bcrypt hasher of the given cost, an
// error when it is outside bcrypt's 4 to 31. (bcrypt would hash a lower
// cost at 10 and every hash would then need rehashing.)
func NewDefaultPasswordHasher(cost int) (DefaultPasswordHasher, error) {
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return DefaultPasswordHasher{}, fmt.Errorf("%w: %d", ErrInvalidCost, cost)
	}
	return DefaultPasswordHasher{cost: cost}, nil
}

// Cost returns the bcrypt cost of new hashes.
func (h DefaultPasswordHasher) Cost() int {
	if h.cost == 0 {
		return bcrypt.DefaultCost
	}
	return h.cost
}

// Hash returns a bcrypt hash ("$2a$10$...") of password.
func (h DefaultPasswordHasher) Hash(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), h.Cost())
	if errors.Is(err, bcrypt.ErrPasswordTooLong) {
		return "", ErrPasswordTooLong
	}
	if err != nil {
		return "", fmt.Errorf("hashing password: %w", err)
	}
	return string(b), nil
}

// Check reports whether password matches hash (password_verify). It takes
// as long for a wrong password as for a right one. A password over 72
// bytes never matches: bcrypt would compare only its first 72, so a
// longer one sharing them would be accepted.
func (h DefaultPasswordHasher) Check(password, hash string) bool {
	if len(password) > 72 {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// NeedsRehash reports whether hash is not a bcrypt hash of the hasher's
// cost (password_needs_rehash).
func (h DefaultPasswordHasher) NeedsRehash(hash string) bool {
	cost, err := bcrypt.Cost([]byte(hash))
	return err != nil || cost != h.Cost()
}
