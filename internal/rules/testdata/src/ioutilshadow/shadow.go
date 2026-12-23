package ioutilshadow

type fake struct{}

func (fake) ReadFile(string) ([]byte, error) { return nil, nil }

// A local identifier named ioutil must not trigger the rule: the rule keys
// off type information, not the spelling of the receiver.
var ioutil = fake{}

func Shadowed() {
	_, _ = ioutil.ReadFile("name")
}
