package rbxlx

import (
	"bytes"
	"strings"
	"testing"

	"github.com/robloxapi/rbxfile"
)

func TestSecurityCapabilitiesAndContentSourcesSurviveEncodeAndDecode(t *testing.T) {
	image := rbxfile.NewInstance("EditableImage", 0)
	label := rbxfile.NewInstance("ImageLabel", 0)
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

func TestPhysicalPropertiesKeepAcousticAbsorptionThroughEncodeAndDecode(t *testing.T) {
	want := rbxfile.ValuePhysicalProperties{
		CustomPhysics:      true,
		Density:            1,
		Friction:           2,
		Elasticity:         3,
		FrictionWeight:     0.15625,
		ElasticityWeight:   1.25,
		AcousticAbsorption: 0.5,
	}
	part := rbxfile.NewInstance("Part", 0)
	part.Properties["CustomPhysicalProperties"] = want

	var buf bytes.Buffer
	if _, err := (Encoder{}).Encode(&buf, &rbxfile.Root{Instances: []*rbxfile.Instance{part}}); err != nil {
		t.Fatalf("encode: %s", err)
	}
	decoded, _, err := Decoder{}.Decode(&buf)
	if err != nil {
		t.Fatalf("decode: %s", err)
	}
	if got := decoded.Instances[0].Properties["CustomPhysicalProperties"]; got != want {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

// A file written before AcousticAbsorption existed has no such element.
func TestPhysicalPropertiesWithoutAcousticAbsorptionDecodeWithAbsorptionOfOne(t *testing.T) {
	const document = `<roblox version="4"><Item class="Part" referent="RBX0"><Properties>` +
		`<PhysicalProperties name="CustomPhysicalProperties"><CustomPhysics>true</CustomPhysics>` +
		`<Density>1</Density><Friction>2</Friction><Elasticity>3</Elasticity>` +
		`<FrictionWeight>4</FrictionWeight><ElasticityWeight>5</ElasticityWeight>` +
		`</PhysicalProperties></Properties></Item></roblox>`
	decoded, _, err := Decoder{}.Decode(strings.NewReader(document))
	if err != nil {
		t.Fatalf("decode: %s", err)
	}
	want := rbxfile.ValuePhysicalProperties{
		CustomPhysics:      true,
		Density:            1,
		Friction:           2,
		Elasticity:         3,
		FrictionWeight:     4,
		ElasticityWeight:   5,
		AcousticAbsorption: 1,
	}
	if got := decoded.Instances[0].Properties["CustomPhysicalProperties"]; got != want {
		t.Errorf("got %#v, want %#v", got, want)
	}
}
