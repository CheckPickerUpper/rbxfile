package rbxl

import (
	"testing"

	"github.com/robloxapi/rbxfile"
)

func TestSecurityCapabilitiesSurviveEncodeAndDecode(t *testing.T) {
	// The highest bit shows that all 64 bits are kept.
	want := []rbxfile.ValueSecurityCapabilities{0, 1, 1<<63 | 0x0123456789ABCDEF, 1<<64 - 1}
	root := &rbxfile.Root{}
	for _, value := range want {
		root.Instances = append(root.Instances, newInstanceWithProperty("Folder", "Capabilities", value))
	}

	decoded := decodeModel(t, encodeModel(t, root))
	// Encoding what was decoded shows that a decoded value is also accepted
	// by the encoder.
	decodedAgain := decodeModel(t, encodeModel(t, decoded))

	for pass, got := range []*rbxfile.Root{decoded, decodedAgain} {
		if len(got.Instances) != len(want) {
			t.Fatalf("pass %d: got %d instances, want %d", pass, len(got.Instances), len(want))
		}
		for i, inst := range got.Instances {
			if value := inst.Properties["Capabilities"]; value != want[i] {
				t.Errorf("pass %d: instance %d: got %#v, want %#v", pass, i, value, want[i])
			}
		}
	}
}

func TestContentSourcesSurviveEncodeAndDecode(t *testing.T) {
	// Each kind of source is followed by a different kind, so that a URI or
	// object given to the wrong instance is noticed.
	image := rbxfile.NewInstance("EditableImage", 0)
	want := []rbxfile.ValueContentSource{
		{SourceType: rbxfile.ContentSourceURI, URI: "rbxassetid://1"},
		{SourceType: rbxfile.ContentSourceNone},
		{SourceType: rbxfile.ContentSourceObject, Object: image},
		{SourceType: rbxfile.ContentSourceURI, URI: ""},
		{SourceType: rbxfile.ContentSourceObject, Object: nil},
		{SourceType: rbxfile.ContentSourceURI, URI: "rbxassetid://2"},
	}
	root := &rbxfile.Root{}
	for _, value := range want {
		root.Instances = append(root.Instances, newInstanceWithProperty("ImageLabel", "ImageContent", value))
	}
	root.Instances = append(root.Instances, image)

	decoded := decodeModel(t, encodeModel(t, root))
	decodedAgain := decodeModel(t, encodeModel(t, decoded))

	for pass, got := range []*rbxfile.Root{decoded, decodedAgain} {
		if len(got.Instances) != len(want)+1 {
			t.Fatalf("pass %d: got %d instances, want %d", pass, len(got.Instances), len(want)+1)
		}
		gotImage := got.Instances[len(want)]
		if gotImage.ClassName != "EditableImage" {
			t.Fatalf("pass %d: last instance is a %s, want EditableImage", pass, gotImage.ClassName)
		}
		for i, wantValue := range want {
			if wantValue.Object != nil {
				// The object is the decoded copy of the image.
				wantValue.Object = gotImage
			}
			if value := got.Instances[i].Properties["ImageContent"]; value != wantValue {
				t.Errorf("pass %d: instance %d: got %#v, want %#v", pass, i, value, wantValue)
			}
		}
	}
}

// The bytes are written out by hand from the layout that rbx-dom reads and
// writes, so that this decoder cannot agree only with its own encoder.
func TestSecurityCapabilitiesDecodeFromFormatBytes(t *testing.T) {
	// Two values, 1 and 0x0102030405060708. Each is doubled, stored
	// big-endian, and the bytes of the two are interleaved.
	data := []byte{
		0x21,
		0x00, 0x02, 0x00, 0x04, 0x00, 0x06, 0x00, 0x08,
		0x00, 0x0A, 0x00, 0x0C, 0x00, 0x0E, 0x02, 0x10,
	}
	got, n, err := typeArrayFromBytes(data, 2)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(data) {
		t.Errorf("read %d bytes, want %d", n, len(data))
	}
	want := arraySecurityCapabilities{1, 0x0102030405060708}
	gotArray, ok := got.(arraySecurityCapabilities)
	if !ok || len(gotArray) != len(want) || gotArray[0] != want[0] || gotArray[1] != want[1] {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func TestContentSourcesDecodeFromFormatBytes(t *testing.T) {
	data := []byte{
		0x22,
		// Source types Uri (1), None (0), Object (2): doubled, big-endian,
		// interleaved.
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02, 0x00, 0x04,
		// One URI: "a".
		0x01, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 'a',
		// One object: referent 5, doubled, big-endian.
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0A,
		// One external object, which is skipped.
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0E,
	}
	got, n, err := typeArrayFromBytes(data, 3)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(data) {
		t.Errorf("read %d bytes, want %d", n, len(data))
	}
	gotArray, ok := got.(arrayContentSource)
	if !ok || len(gotArray) != 3 {
		t.Fatalf("got %#v, want 3 content sources", got)
	}
	if v := gotArray[0]; v.SourceType != contentSourceURI || string(v.URI) != "a" {
		t.Errorf("value 0: got %#v, want URI a", v)
	}
	if v := gotArray[1]; v.SourceType != contentSourceNone {
		t.Errorf("value 1: got %#v, want no content", v)
	}
	if v := gotArray[2]; v.SourceType != contentSourceObject || v.Object != 5 {
		t.Errorf("value 2: got %#v, want object 5", v)
	}
}
