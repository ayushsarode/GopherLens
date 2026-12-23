package errorwrap

import "fmt"

func Wraps(err error) error {
	return fmt.Errorf("load config: %w", err)
}

func LosesChain(err error) error {
	return fmt.Errorf("load config: %v", err) // want `without %w`
}

func LosesChainString(err error) error {
	return fmt.Errorf("load config: %s", err) // want `without %w`
}

func NotAnError(count int) error {
	return fmt.Errorf("count: %d", count)
}

func StaticOnly() error {
	return fmt.Errorf("static failure")
}

func EscapedPercent(err error) error {
	return fmt.Errorf("100%% done: %v", err) // want `without %w`
}

func Mixed(err, other error) {
	_ = fmt.Errorf("%v: %w", err, other) // want `without %w`
	_ = fmt.Errorf("%w: %s", err, other) // want `without %w`
	_ = fmt.Errorf("%v: %w", "context", other)
	_ = fmt.Errorf("%w: %w", err, other)
	_ = fmt.Errorf("%s: %w", err, err)
	_ = fmt.Errorf("%w: %v", (err), err)
	_ = fmt.Errorf("type %T", err)
	_ = fmt.Errorf("%#v", err)
	_ = fmt.Errorf("%%w: %+v", err) // want `without %w`
}

func Indexed(err, other error) {
	_ = fmt.Errorf("%[2]w: %[1]s", err, other) // want `without %w`
	_ = fmt.Errorf("%[1]v: %[1]w", err)
	_ = fmt.Errorf("%[1]w: %[1]v", err)
	_ = fmt.Errorf("%[3]*.[2]*[1]s", err, 2, 6) // want `without %w`
	_ = fmt.Errorf("%*.*s: %w", 6, 2, "prefix", err)
	_ = fmt.Errorf("%*s: %v", 6, "prefix", err) // want `without %w`
}

func Locations(err, other error) {
	const format = "wrapped %w; missing %v"
	_ = fmt.Errorf(format,
		err,
		other, // want `without %w`
	)
}

func Variadic(args ...any) error {
	return fmt.Errorf("%v", args...)
}

// A non-constant format cannot be analyzed reliably.
func DynamicFormat(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
