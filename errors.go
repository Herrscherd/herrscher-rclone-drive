package rclonedrive

const (
	keyContentSize     = "rclonedrive.error.content_size"
	keyDepositTooLarge = "rclonedrive.error.deposit_too_large"
)

var (
	errContentSize     = &messageError{key: keyContentSize, text: "the content does not hold the size announced: nothing was sent"}
	errDepositTooLarge = &messageError{key: keyDepositTooLarge, text: "the file is larger than the 64 MiB a deposit may hold: nothing was sent"}
)

type messageError struct {
	key  string
	text string
}

func (e *messageError) Error() string { return e.text }

func (e *messageError) MessageKey() string { return e.key }

func (e *messageError) MessageParams() map[string]any { return nil }
