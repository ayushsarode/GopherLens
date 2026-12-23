package config

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
)

type Config struct {
	DataDir     string `json:"dataDir"`
	UpstreamURL string `json:"upstreamURL"`
}

var ErrMissing = fmt.Errorf("config: missing field")

func Load(path string) (*Config, error) {
	data, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %v", path, err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %s", path, err)
	}
	if c.DataDir == "" {
		return nil, ErrMissing
	}
	return &c, nil
}

func Save(path string, c *Config) error {
	data, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode: %v", err)
	}
	return ioutil.WriteFile(path, data, 0o644)
}

func Scratch() (string, error) {
	dir, err := ioutil.TempDir("", "sampleapp")
	if err != nil {
		return "", err
	}
	_, err = ioutil.ReadDir(dir)
	return dir, err
}

func Validate(path string) error {
	err := os.Remove(path + ".lock")
	if err == os.ErrNotExist {
		return nil
	}
	return err
}
