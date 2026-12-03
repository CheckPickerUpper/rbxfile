package rbxl

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/robloxapi/rbxfile"
)

// encodeModel encodes root as a binary model.
func encodeModel(t *testing.T, root *rbxfile.Root) []byte {
	t.Helper()
	var buf bytes.Buffer
	warn, err := Encoder{Mode: Model}.Encode(&buf, root)
	if err != nil {
		t.Fatalf("encode: %s", err)
	}
	if warn != nil {
		t.Fatalf("encode warned: %s", warn)
	}
	return buf.Bytes()
}

// decodeModel decodes a binary model.
func decodeModel(t *testing.T, file []byte) *rbxfile.Root {
	t.Helper()
	root, warn, err := Decoder{Mode: Model}.Decode(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("decode: %s", err)
	}
	if warn != nil {
		t.Fatalf("decode warned: %s", warn)
	}
	return root
}

// newInstanceWithProperty returns an instance of the class with one property.
func newInstanceWithProperty(className, property string, value rbxfile.Value) *rbxfile.Instance {
	inst := rbxfile.NewInstance(className, 0)
	inst.Properties[property] = value
	return inst
}

// recompressWithZstd returns a copy of an uncompressed binary file in which
// the data of every chunk but the last is compressed with zstd, as Roblox
// Studio writes it.
func recompressWithZstd(t *testing.T, file []byte) []byte {
	t.Helper()
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()

	// The file header is 32 bytes. Each chunk has a 16 byte header: name,
	// compressed length, uncompressed length, reserved.
	const fileHeader, chunkHeader = 32, 16
	out := append([]byte(nil), file[:fileHeader]...)
	for rest := file[fileHeader:]; len(rest) > 0; {
		if binary.LittleEndian.Uint32(rest[4:8]) != 0 {
			t.Fatal("chunk is already compressed")
		}
		length := binary.LittleEndian.Uint32(rest[8:12])
		data := rest[chunkHeader : chunkHeader+length]
		if string(rest[:4]) == "END\x00" {
			// Roblox never compresses the last chunk.
			out = append(out, rest[:chunkHeader+length]...)
			break
		}
		compressed := encoder.EncodeAll(data, nil)

		out = append(out, rest[:4]...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(compressed)))
		out = binary.LittleEndian.AppendUint32(out, length)
		out = append(out, 0, 0, 0, 0)
		out = append(out, compressed...)
		rest = rest[chunkHeader+length:]
	}
	return out
}

func TestDecodeModelWithZstdCompressedChunks(t *testing.T) {
	root := &rbxfile.Root{Instances: []*rbxfile.Instance{
		newInstanceWithProperty("StringValue", "Value", rbxfile.ValueString("compressed with zstd")),
	}}
	var uncompressed bytes.Buffer
	if _, err := (Encoder{Mode: Model, Uncompressed: true}).Encode(&uncompressed, root); err != nil {
		t.Fatalf("encode: %s", err)
	}

	decoded := decodeModel(t, recompressWithZstd(t, uncompressed.Bytes()))

	if len(decoded.Instances) != 1 {
		t.Fatalf("got %d instances, want 1", len(decoded.Instances))
	}
	got, ok := decoded.Instances[0].Properties["Value"].(rbxfile.ValueString)
	if !ok || string(got) != "compressed with zstd" {
		t.Errorf("got %#v, want the encoded string", decoded.Instances[0].Properties["Value"])
	}
}
