package rbxlx

import (
	"bytes"
	"strings"
	"testing"

	"github.com/robloxapi/rbxfile"
)

func TestSecurityCapabilitiesAndContentSourcesSurviveEncodeAndDecode(t *testing.T) {
	image := rbxfile.NewInstance("EditableImage")
	label := rbxfile.NewInstance("ImageLabel")
	label.Properties["Capabilities"] = rbxfile.ValueSecurityCapabilities(1<<63 | 5)
	label.Properties["ImageContent"] = rbxfile.ValueContentSource{
		SourceType: rbxfile.ContentSourceURI,
		URI:        "rbxassetid://1",
	}
	label.Properties["MaskContent"] = rbxfile.ValueContentSource{
		SourceType: rbxfile.ContentSourceObject,
		Object:     image,
	}
	root := &rbxfile.Root{Instances: []*rbxfile.Instance{label, image}}

	var buf bytes.Buffer
	if _, err := (Encoder{}).Encode(&buf, root); err != nil {
		t.Fatalf("encode: %s", err)
	}
	// The forms are the ones rbx-dom documents for the XML format.
	for _, form := range []string{
		`<SecurityCapabilities name="Capabilities">9223372036854775813</SecurityCapabilities>`,
		`<Content name="ImageContent"><uri>rbxassetid://1</uri></Content>`,
		`<Content name="MaskContent"><Ref>`,
	} {
		if !strings.Contains(buf.String(), form) {
			t.Errorf("encoded document lacks %s:\n%s", form, buf.String())
		}
	}

	decoded, warn, err := Decoder{}.Decode(&buf)
	if err != nil {
		t.Fatalf("decode: %s", err)
	}
	if warn != nil {
		t.Fatalf("decode warned: %s", warn)
	}
	if len(decoded.Instances) != 2 {
		t.Fatalf("got %d instances, want 2", len(decoded.Instances))
	}
	got := decoded.Instances[0].Properties
	if value := got["Capabilities"]; value != label.Properties["Capabilities"] {
		t.Errorf("Capabilities: got %#v, want %#v", value, label.Properties["Capabilities"])
	}
	if value := got["ImageContent"]; value != label.Properties["ImageContent"] {
		t.Errorf("ImageContent: got %#v, want %#v", value, label.Properties["ImageContent"])
	}
	wantMask := rbxfile.ValueContentSource{
		SourceType: rbxfile.ContentSourceObject,
		Object:     decoded.Instances[1],
	}
	if value := got["MaskContent"]; value != wantMask {
		t.Errorf("MaskContent: got %#v, want the decoded EditableImage", value)
	}
}
