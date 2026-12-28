package main

import (
	"errors"
	"fmt"
)

// Text ist eine Meldung in beiden Sprachen der Weboberfläche. Protokolliert wird Englisch.
type Text struct {
	EN string `json:"en"`
	DE string `json:"de"`
}

func (t Text) Error() string { return t.EN }

func msg(en, de string, args ...any) Text {
	if len(args) == 0 {
		return Text{en, de}
	}
	return Text{fmt.Sprintf(en, args...), fmt.Sprintf(de, args...)}
}

// asText macht aus einem beliebigen Fehler eine Meldung; Systemfehler bleiben unübersetzt.
func asText(err error) Text {
	var t Text
	if errors.As(err, &t) {
		return t
	}
	return Text{err.Error(), err.Error()}
}
