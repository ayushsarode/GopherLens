package errorcompare

import . "io"

func DotImport(err error) bool {
	return err == EOF
}
