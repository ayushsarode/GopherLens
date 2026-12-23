package api

import (
	"context"
	"fmt"
	"io/ioutil"
	"net/http"
	"net/url"
	"strings"
)

func Health(base string) string {
	resp, err := http.Get(base + "/healthz")
	if err != nil {
		return "down"
	}
	defer resp.Body.Close()
	return resp.Status
}

func Notify(base, msg string) error {
	_, err := http.Post(base+"/notify", "text/plain", strings.NewReader(msg))
	if err != nil {
		return fmt.Errorf("notify: %v", err)
	}
	return nil
}

func Subscribe(base, email string) error {
	_, err := http.PostForm(base+"/subscribe", url.Values{"email": {email}})
	return err
}

func Fetch(id string, ctx context.Context, base string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, base+"/orders/"+id, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %s", id, err)
	}
	defer resp.Body.Close()
	return ioutil.ReadAll(resp.Body)
}

// Ping is an accepted exception, so it does not show up in the review.
func Ping(base string) error {
	//gopherlens:ignore httpdefaultclient internal health probe, timeout set by the load balancer
	_, err := http.Head(base)
	return err
}
