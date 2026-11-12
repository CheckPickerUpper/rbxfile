package rbxl

import (
	"os"
	"testing"

	"github.com/robloxapi/rbxfile"
)

// countDescendants returns the number of instances below inst.
func countDescendants(inst *rbxfile.Instance) int {
	n := len(inst.Children)
	for _, child := range inst.Children {
		n += countDescendants(child)
	}
	return n
}

// countPropertiesOfType returns how many properties under insts hold a value
// whose type has the given name.
func countPropertiesOfType(insts []*rbxfile.Instance, typeName string) int {
	n := 0
	for _, inst := range insts {
		for _, value := range inst.Properties {
			if value.Type().String() == typeName {
				n++
			}
		}
		n += countPropertiesOfType(inst.Children, typeName)
	}
	return n
}

// The capture was written by Roblox Studio in November 2025. Its chunks are
// zstd-compressed, and it holds properties of binary types 0x21
// (SecurityCapabilities) and 0x22 (Content).
func TestDecodeModelWrittenByCurrentStudio(t *testing.T) {
	file, err := os.Open("testdata/studio_moon_save_capture.rbxm")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	root, warn, err := Decoder{Mode: Model}.Decode(file)
	if err != nil {
		t.Fatalf("decode: %s", err)
	}
	if warn != nil {
		t.Fatalf("decode warned: %s", warn)
	}

	if len(root.Instances) != 2 {
		t.Fatalf("got %d roots, want 2", len(root.Instances))
	}
	wantRoots := []struct {
		className   string
		name        string
		descendants int
	}{
		{className: "StringValue", name: "CarryNew", descendants: 438},
		{className: "Folder", descendants: 439},
	}
	for i, want := range wantRoots {
		got := root.Instances[i]
		if got.ClassName != want.className {
			t.Errorf("root %d: got class %s, want %s", i, got.ClassName, want.className)
		}
		if name := got.Properties["Name"]; want.name != "" && (name == nil || name.String() != want.name) {
			t.Errorf("root %d: got name %v, want %q", i, name, want.name)
		}
		if n := countDescendants(got); n != want.descendants {
			t.Errorf("root %d: got %d descendants, want %d", i, n, want.descendants)
		}
	}

	for _, typeName := range []string{"SecurityCapabilities", "ContentSource"} {
		if n := countPropertiesOfType(root.Instances, typeName); n == 0 {
			t.Errorf("no property of type %s was decoded", typeName)
		}
	}
}
