package errorcompareimport

import "io"

func Unexpected(err error) bool {
	return err == io.ErrUnexpectedEOF // want `use errors.Is`
}

func Again(err error) bool {
	return err != io.ErrClosedPipe // want `use errors.Is`
}

func SentinelFirst(err error) bool {
	return io.ErrShortWrite == err // want `use errors.Is`
}

func Shadowed(err error) bool {
	errors := []error{io.ErrNoProgress}
	return err == errors[0] // want `use errors.Is`
}
