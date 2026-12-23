package httpclient

import "net/http"

// Package-level helpers all issue requests through http.DefaultClient.
func PackageLevel(url string) {
	http.Get(url)                     // want `uses http.DefaultClient`
	http.Head(url)                    // want `uses http.DefaultClient`
	http.Post(url, "text/plain", nil) // want `uses http.DefaultClient`
	http.PostForm(url, nil)           // want `uses http.DefaultClient`
}

// Using the default client directly is reported too.
func ExplicitDefault(url string) {
	http.DefaultClient.Get(url) // want `uses http.DefaultClient`
	http.DefaultClient.Do(nil)  // want `uses http.DefaultClient`
}

// A caller-supplied client may have a timeout configured.
func CallerClient(client *http.Client, url string) {
	client.Get(url)
	client.Post(url, "text/plain", nil)
	client.Do(nil)
}

// A type with a similar method name must not match.
type fetcher struct{}

func (fetcher) Get(string) {}

func Local(f fetcher, url string) {
	f.Get(url)
}
