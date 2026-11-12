package rbxl

import (
	"testing"

	"github.com/robloxapi/rbxfile"
)

// The bytes are the example in rbx-dom's description of the format: a default
// value, a custom value, a default value that is flagged as having
// AcousticAbsorption, and a custom value that has it.
func TestPhysicalPropertiesDecodeFromFormatBytes(t *testing.T) {
	data := []byte{
		0x19,
		0x00,
		0x01, 0x33, 0x33, 0x33, 0x3f, 0x9a, 0x99, 0x99, 0x3e, 0x00, 0x00, 0x00, 0x3f, 0x00, 0x00, 0x80, 0x3f, 0x00, 0x00, 0x80, 0x3f,
		0x02,
		0x03, 0x00, 0x00, 0x80, 0x3e, 0x00, 0x00, 0x00, 0x3f, 0x00, 0x00, 0x00, 0x3e, 0x00, 0x00, 0x80, 0x3f, 0x00, 0x00, 0x80, 0x3e, 0x00, 0x00, 0x00, 0x3f,
	}
	array, n, err := typeArrayFromBytes(data, 4)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(data) {
		t.Errorf("read %d bytes, want %d", n, len(data))
	}

	type fields struct {
		custom                                            bool
		density, friction, elasticity, frictionW, elastiW float32
	}
	want := []fields{
		{},
		{custom: true, density: 0.7, friction: 0.3, elasticity: 0.5, frictionW: 1, elastiW: 1},
		{},
		{custom: true, density: 0.25, friction: 0.5, elasticity: 0.125, frictionW: 1, elastiW: 0.25},
	}
	for i, want := range want {
		value := decodeValue(array.Get(i)).(rbxfile.ValuePhysicalProperties)
		got := fields{
			custom:     value.CustomPhysics,
			density:    value.Density,
			friction:   value.Friction,
			elasticity: value.Elasticity,
			frictionW:  value.FrictionWeight,
			elastiW:    value.ElasticityWeight,
		}
		if got != want {
			t.Errorf("value %d: got %+v, want %+v", i, got, want)
		}
	}
}
