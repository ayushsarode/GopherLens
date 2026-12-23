package ioutilpkg

import "io/ioutil"

func ReadFile(name string) ([]byte, error) {
	return ioutil.ReadFile(name) // want `io/ioutil.ReadFile is deprecated; use os.ReadFile`
}

func ReadDir(name string) {
	_, _ = ioutil.ReadDir(name) // want `os.ReadDir.*fs.DirEntry.*fs.FileInfo.*partial results`
}

func TempDir() (string, error) {
	return ioutil.TempDir("", "gopherlens") // want `io/ioutil.TempDir is deprecated; use os.MkdirTemp`
}
