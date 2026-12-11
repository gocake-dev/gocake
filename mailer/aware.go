package mailer

import "sync"

// Factory creates a Mailer instance for a registered mailer name.
type Factory func(config ...any) (*Mailer, error)

var (
	mailerRegistryMu sync.RWMutex
	mailerRegistry   = map[string]Factory{}
)

// RegisterMailer registers a mailer factory under name (e.g. "User" or "Test")
// for lookup through MailerAwareTrait.GetMailer.
func RegisterMailer(name string, factory Factory) {
	mailerRegistryMu.Lock()
	defer mailerRegistryMu.Unlock()
	mailerRegistry[name] = factory
}

// DropMailer removes a registered mailer factory by name.
func DropMailer(name string) {
	mailerRegistryMu.Lock()
	defer mailerRegistryMu.Unlock()
	delete(mailerRegistry, name)
}

// ResetMailers removes all registered mailer factories.
func ResetMailers() {
	mailerRegistryMu.Lock()
	defer mailerRegistryMu.Unlock()
	clear(mailerRegistry)
}

// MailerAwareTrait provides GetMailer to types that embed it, such as
// controllers and console commands (CakePHP's Cake\Mailer\MailerAwareTrait).
type MailerAwareTrait struct{}

// GetMailer instantiates the registered mailer named name with optional config
// (profile name string or config map), returning *MissingMailerError if unknown.
func (MailerAwareTrait) GetMailer(name string, config ...any) (*Mailer, error) {
	mailerRegistryMu.RLock()
	factory, ok := mailerRegistry[name]
	mailerRegistryMu.RUnlock()
	if !ok {
		return nil, &MissingMailerError{Name: name}
	}
	return factory(config...)
}
