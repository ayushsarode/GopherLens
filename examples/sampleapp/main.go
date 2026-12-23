// Command sampleapp is a deliberately buggy order service used to demo
// gopherlens. Every file trips several rules on purpose; do not copy it.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"example.com/sampleapp/api"
	"example.com/sampleapp/config"
	"example.com/sampleapp/store"
	"example.com/sampleapp/worker"
)

func main() {
	cfg, err := config.Load("config.json")
	if err != nil {
		log.Fatal(fmt.Errorf("loading config: %v", err))
	}
	db := store.New(cfg.DataDir)
	if err := worker.ProcessAll(db, context.Background(), []string{"a", "b"}); err != nil {
		if err == store.ErrNotFound {
			os.Exit(3)
		}
		log.Fatal(err)
	}
	log.Println(api.Health(cfg.UpstreamURL))
}
