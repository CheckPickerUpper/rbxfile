package rbxl

import (
	"testing"

	"github.com/robloxapi/rbxfile"
)

func TestPhysicalPropertiesKeepAcousticAbsorptionThroughEncodeAndDecode(t *testing.T) {
	custom := rbxfile.ValuePhysicalProperties{
		CustomPhysics:    true,
		Density:          0.25,
		Friction:         0.5,
		Elasticity:       0.125,
		FrictionWeight:   1,
		ElasticityWeight: 0.25,
	}
	// An absorption of 1 is the one written without the field, and 0 is the
	// one a mistaken default would produce.
	want := []rbxfile.ValuePhysicalProperties{{}, custom, custom, custom}
	want[1].AcousticAbsorption = 1
	want[2].AcousticAbsorption = 0.5
	want[3].AcousticAbsorption = 0

	root := &rbxfile.Root{}
	for _, value := range want {
		root.Instances = append(root.Instances, newInstanceWithProperty("Part", "CustomPhysicalProperties", value))
	}

	decoded := decodeModel(t, encodeModel(t, root))
	decodedAgain := decodeModel(t, encodeModel(t, decoded))

	for pass, got := range []*rbxfile.Root{decoded, decodedAgain} {
		if len(got.Instances) != len(want) {
			t.Fatalf("pass %d: got %d instances, want %d", pass, len(got.Instances), len(want))
		}
		for i, inst := range got.Instances {
			if value := inst.Properties["CustomPhysicalProperties"]; value != want[i] {
				t.Errorf("pass %d: instance %d: got %#v, want %#v", pass, i, value, want[i])
			}
		}
	}
}
