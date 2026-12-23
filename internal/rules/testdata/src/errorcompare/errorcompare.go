package errorcompare

import (
	"errors"
	"io"
)

var ErrNotFound = errors.New("not found")

func Sentinel(err error) bool {
	return err == ErrNotFound // want `Direct error comparison with ==; use errors.Is if wrapped errors should also match`
}

// Readers must return io.EOF itself, not a wrapped error.
func EndOfInput(err error) bool {
	return err == io.EOF
}

func MoreInput(err error) bool {
	return (io.EOF) != err
}

func UnexpectedEOF(err error) bool {
	return err == io.ErrUnexpectedEOF // want `use errors.Is`
}

func Shadowed(err error, io struct{ EOF error }) bool {
	return err == io.EOF // want `use errors.Is`
}

func NotEqual(err error) bool {
	return err != ErrNotFound // want `Direct error comparison with !=; use errors.Is if wrapped errors should also match`
}

func Nil(err error) bool {
	return err == nil
}

func Numbers(a, b int) bool {
	return a == b
}

func Correct(err error) bool {
	return errors.Is(err, ErrNotFound)
}
