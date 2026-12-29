package rclonedrive

import "fmt"

const (
	keyContentSize     = "rclonedrive.error.content_size"
	keyDepositTooLarge = "rclonedrive.error.deposit_too_large"
	bytesPerMiB        = 1 << 20
)

var (
	errContentSize     = &messageError{key: keyContentSize, text: "the content does not hold the size announced: nothing was sent"}
	errDepositTooLarge = &messageError{
		key:    keyDepositTooLarge,
		text:   fmt.Sprintf("the file is larger than the %d MiB a deposit may hold: nothing was sent", CopyBytes/bytesPerMiB),
		params: map[string]any{"MiB": CopyBytes / bytesPerMiB},
	}
)

type messageError struct {
	key    string
	text   string
	params map[string]any
	cause  error
}

func (e *messageError) Error() string { return e.text }

func (e *messageError) Unwrap() error { return e.cause }

func (e *messageError) MessageKey() string { return e.key }

func (e *messageError) MessageParams() map[string]any { return e.params }
