package mail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"strings"
	"testing"
)

func TestBuildMultipartMessage(t *testing.T) {
	from := &netmail.Address{Name: "Dash Board", Address: "from@example.com"}
	to := []*netmail.Address{{Address: "a@example.com"}}
	cc := []*netmail.Address{{Address: "b@example.com"}}

	raw := build(from, to, cc, Message{Subject: "GRAB – low end", Text: "plain é", HTML: "<b>html é</b>"})

	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("Cc"); !strings.Contains(got, "b@example.com") {
		t.Fatalf("Cc = %q", got)
	}
	if got := msg.Header.Get("Bcc"); got != "" {
		t.Fatalf("Bcc leaked into headers: %q", got)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "GRAB – low end" {
		t.Fatalf("subject = %q, err = %v", subject, err)
	}

	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("content type = %q, err = %v", mediaType, err)
	}
	r := multipart.NewReader(msg.Body, params["boundary"])
	var bodies []string
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(quotedprintable.NewReader(p))
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, string(b))
	}
	if len(bodies) != 2 || bodies[0] != "plain é" || bodies[1] != "<b>html é</b>" {
		t.Fatalf("bodies = %q", bodies)
	}
}

func TestSendRejectsBadInput(t *testing.T) {
	s := Sender{Host: "localhost", Port: "25", FromAddr: "from@example.com"}
	if err := s.Send(Message{Text: "x"}); err == nil {
		t.Fatal("expected error for no recipients")
	}
	if err := s.Send(Message{To: []string{"not an address"}, Text: "x"}); err == nil {
		t.Fatal("expected error for invalid recipient")
	}
}

func TestBuildInlineImage(t *testing.T) {
	from := &netmail.Address{Address: "from@example.com"}
	to := []*netmail.Address{{Address: "a@example.com"}}
	img := []byte("\x89PNG fake image bytes that are long enough to wrap across more than one base64 line of seventy six")
	raw := build(from, to, nil, Message{
		Subject: "chart",
		Text:    "plain",
		HTML:    `<img src="cid:chart@x">`,
		Inline:  []Inline{{ContentID: "chart@x", ContentType: "image/png", Filename: "chart.png", Data: img}},
	})

	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	alt := multipart.NewReader(msg.Body, params["boundary"])
	if _, err := alt.NextPart(); err != nil {
		t.Fatal(err)
	}
	htmlPart, err := alt.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	mediaType, relParams, err := mime.ParseMediaType(htmlPart.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/related" {
		t.Fatalf("html part is %q, err %v", mediaType, err)
	}
	rel := multipart.NewReader(htmlPart, relParams["boundary"])
	page, err := rel.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(page))
	if string(body) != `<img src="cid:chart@x">` {
		t.Fatalf("html = %q", body)
	}
	image, err := rel.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if got := image.Header.Get("Content-ID"); got != "<chart@x>" {
		t.Fatalf("Content-ID = %q", got)
	}
	data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, image))
	if err != nil || !bytes.Equal(data, img) {
		t.Fatalf("image bytes = %q, err %v", data, err)
	}
	if _, err := rel.NextPart(); err != io.EOF {
		t.Fatalf("expected end of related parts, got %v", err)
	}
}
