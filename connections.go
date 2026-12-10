package murphy

import (
	"errors"
	"net/mail"
)

func (c *Connection) Validate() error {
	var errs []error
	if email := c.GetEmail(); email != nil {
		if _, err := mail.ParseAddress(email.GetFrom()); err != nil {
			errs = append(errs, invalid("email.from", "must be an email address, as in Murphy <murphy@example.com>"))
		}
		if c.GetSecret() != "" && email.GetUsername() == "" {
			errs = append(errs, invalid("email.username", "is required with a secret"))
		}
	}
	if c.GetSecret() != "" {
		errs = append(errs, validSecretReference("secret", c.GetSecret()))
	}
	return errors.Join(errs...)
}

func (t ConnectionType) Text() string {
	return enumText(t, "CONNECTION_TYPE_")
}

func ConnectionTypeFromText(text string) ConnectionType {
	return enumFromText[ConnectionType](ConnectionType_value, "CONNECTION_TYPE_", text)
}

func (s ConnectionStatus) Text() string {
	return enumText(s, "CONNECTION_STATUS_")
}

func ConnectionStatusFromText(text string) ConnectionStatus {
	return enumFromText[ConnectionStatus](ConnectionStatus_value, "CONNECTION_STATUS_", text)
}
