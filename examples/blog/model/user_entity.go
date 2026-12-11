package model

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// User is a row of the users table. Password holds a bcrypt hash once the
// user is saved; it is left out of JSON, so the hash never reaches the
// session store or an API response. JSON keys are the column names, as
// CakePHP serializes an entity, so the identity read back from the
// session has its "id".
type User struct {
	orm.Entity
	ID       int       `json:"id"`
	Email    string    `json:"email"`
	Password string    `json:"-"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
}

// Accessible opens only the email and password to form data, so a
// registration form cannot set anything else.
func (User) Accessible() map[string]bool {
	return map[string]bool{"email": true, "password": true}
}
