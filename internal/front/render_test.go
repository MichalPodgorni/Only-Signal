package front

import (
	"testing"

	"maunium.net/go/mautrix/event"
)

func TestRender(t *testing.T) {
	for _, c := range []struct {
		name string
		msg  event.MessageEventContent
		want string
	}{
		{"text", event.MessageEventContent{MsgType: event.MsgText, Body: "hi"}, "hi"},
		{"photo without a caption", event.MessageEventContent{MsgType: event.MsgImage, Body: "a.jpg", FileName: "a.jpg"}, ""},
		{"photo, old style", event.MessageEventContent{MsgType: event.MsgImage, Body: "a.jpg"}, ""},
		{"photo with a caption", event.MessageEventContent{MsgType: event.MsgImage, Body: "look", FileName: "a.jpg"}, "look"},
		{"place", event.MessageEventContent{MsgType: event.MsgLocation, Body: "Home", GeoURI: "geo:52.1,21.0;u=10"}, "Home\nhttps://www.openstreetmap.org/?mlat=52.1&mlon=21.0"},
		{"place with a height", event.MessageEventContent{MsgType: event.MsgLocation, GeoURI: "geo:52.1,21.0,100"}, "https://www.openstreetmap.org/?mlat=52.1&mlon=21.0"},
		{"broken place", event.MessageEventContent{MsgType: event.MsgLocation, Body: "Home", GeoURI: "geo:"}, "Home"},
	} {
		if got := render(&c.msg); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
