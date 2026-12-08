package hotkeysettings

import "runix/internal/waylandhotkey"

// registrationError compares protocol evidence, never human-readable descriptions.
func registrationError(chosen, effective *waylandhotkey.Trigger) error {
	if chosen == nil || effective == nil {
		return &OperationError{
			Result: ResultUnconfirmed, Code: "trigger_unconfirmed",
			Message: "The system did not confirm the chosen shortcut. The assignment was not changed.",
		}
	}
	if chosen.ValidateWire() != nil || effective.ValidateWire() != nil {
		return &OperationError{
			Result: ResultUnconfirmed, Code: "trigger_unconfirmed",
			Message: "The system did not provide a valid shortcut combination.",
		}
	}
	if !chosen.Equal(*effective) {
		return &OperationError{
			Result: ResultMismatch, Code: "trigger_mismatch",
			Message: "The system registered a different shortcut. It cannot run this action.",
		}
	}
	return nil
}

func systemRegistrationError(a Assignment, result BindingResult) error {
	if result.Error != nil {
		return result.Error
	}
	if result.Status != "" && result.Status != ResultActive && result.Status != ResultRegistered {
		return &OperationError{Result: result.Status, Message: "The system did not register the chosen shortcut."}
	}
	if result.Generation == 0 {
		return &OperationError{
			Result: ResultUnconfirmed, Code: "registration_unconfirmed",
			Message: "The system did not confirm the current shortcut registration.",
		}
	}
	return registrationError(a.Preferred, result.Effective)
}
