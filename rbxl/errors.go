package rbxl

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/robloxapi/rbxfile"
)

// NilReader is a read given no io.Reader.
type NilReader struct{}

func (NilReader) Error() string {
	return "nil reader"
}

// NilWriter is a write given no io.Writer.
type NilWriter struct{}

func (NilWriter) Error() string {
	return "nil writer"
}

// NilRoot is an encode given no rbxfile.Root.
type NilRoot struct{}

func (NilRoot) Error() string {
	return "Root is nil"
}

var (
	// Indicates an unexpected file signature.
	errInvalidSig = errors.New("invalid signature")
	// Indicates a chunk signature not known by the codec.
	errUnknownChunkSig = errors.New("unknown chunk signature")
	// Indicates that the end chunk is compressed, where it is expected to be
	// uncompressed.
	errEndChunkCompressed = errors.New("end chunk is compressed")
	// Indicates unexpected content within the end chunk.
	errEndChunkContent = errors.New("end chunk content is not `</roblox>`")
	// Indicates that there are additional chunks that follow the end chunk.
	errEndChunkNotLast = errors.New("end chunk is not the last chunk")
)

// errUnrecognizedVersion indicates a format version not recognized by the
// codec.
type errUnrecognizedVersion uint16

func (err errUnrecognizedVersion) Error() string {
	return fmt.Sprintf("unrecognized version %d", err)
}

// errUnknownType indicates a property data type not known by the codec.
type errUnknownType typeID

func (err errUnknownType) Error() string {
	return fmt.Sprintf("unknown data type 0x%X", byte(err))
}

// errReserve indicates an unexpected value for bytes that are presumed to be
// reserved.
type errReserve struct {
	// Offset marks the location of the reserved bytes.
	Offset int64
	// Bytes is the unexpected content of the reserved bytes.
	Bytes []byte
}

func (err errReserve) Error() string {
	return fmt.Sprintf("unexpected content for reserved bytes near %d: % 02X", err.Offset, err.Bytes)
}

type errParentArray struct {
	Children int
	Parent   int
}

func (err errParentArray) Error() string {
	return fmt.Sprintf("length of parents array (%d) does not match length of children array (%d)", err.Parent, err.Children)
}

// ErrXML indicates the unexpected detection of the legacy XML format.
var ErrXML = errors.New("unexpected XML format")

// ValueError is an error that is produced by a Value of a certain Type.
type ValueError struct {
	Type byte

	Cause error
}

func (err ValueError) Error() string {
	return fmt.Sprintf("type %s (0x%X): %s", typeID(err.Type).String(), err.Type, err.Cause.Error())
}

func (err ValueError) Unwrap() error {
	return err.Cause
}

// XMLError wraps an error that occurred while parsing the legacy XML format.
type XMLError struct {
	Cause error
}

func (err XMLError) Error() string {
	if err.Cause == nil {
		return "decoding XML"
	}
	return "decoding XML: " + err.Cause.Error()
}

func (err XMLError) Unwrap() error {
	return err.Cause
}

// CodecError wraps an error that occurred while encoding or decoding a binary
// format model.
type CodecError struct {
	Cause error
}

func (err CodecError) Error() string {
	if err.Cause == nil {
		return "codec error"
	}
	return "codec error: " + err.Cause.Error()
}

func (err CodecError) Unwrap() error {
	return err.Cause
}

// DataError wraps an error that occurred while encoding or decoding byte data.
type DataError struct {
	// Offset is the byte offset where the error occurred.
	Offset int64

	Cause error
}

func (err DataError) Error() string {
	var s strings.Builder
	s.WriteString("data error")
	if err.Offset >= 0 {
		s.WriteString(" at ")
		s.Write(strconv.AppendInt(nil, err.Offset, 10))
	}
	if err.Cause != nil {
		s.WriteString(": ")
		s.WriteString(err.Cause.Error())
	}
	return s.String()
}

func (err DataError) Unwrap() error {
	return err.Cause
}

// PropertyRefusal is why a property cannot be written as one column: the
// Encoder skips the property with this as the warning's cause, and a Builder
// refuses the subtree that holds it.
//
//sumtype:decl
type PropertyRefusal interface {
	error
	isPropertyRefusal()
}

func (NilPropertyValue) isPropertyRefusal()        {}
func (UnknownPropertyType) isPropertyRefusal()     {}
func (NonCFrameOptional) isPropertyRefusal()       {}
func (UniqueIdOutsidePlace) isPropertyRefusal()    {}
func (MismatchedPropertyTypes) isPropertyRefusal() {}

// SkippedProperty is the warning cause of a property the Encoder left out of
// the file, and Refusal is why.
type SkippedProperty struct {
	Refusal PropertyRefusal
}

func (err SkippedProperty) Error() string {
	return err.Refusal.Error() + ", chunk skipped"
}

func (err SkippedProperty) Unwrap() error {
	return err.Refusal
}

// NilPropertyValue is a property that cannot be written because an instance
// holds it with a nil value.
type NilPropertyValue struct {
	Class    string
	Property string
	// Instance is the referent of the instance holding the nil value.
	Instance int32
}

func (err NilPropertyValue) Error() string {
	return fmt.Sprintf("nil value for property %s.%s in instance #%d", err.Class, err.Property, err.Instance)
}

// UnknownPropertyType is a property that cannot be written because a value
// has a type the binary format has no type ID for.
type UnknownPropertyType struct {
	Class    string
	Property string
	// Instance is the referent of the instance holding the value.
	Instance int32
	Type     rbxfile.Type
}

func (err UnknownPropertyType) Error() string {
	return fmt.Sprintf("unknown type %d for property %s.%s in instance #%d", byte(err.Type), err.Class, err.Property, err.Instance)
}

// NonCFrameOptional is a property that cannot be written because one of its
// optional values holds a type other than CFrame. The format's optional type
// is OptionalCoordinateFrame, whose readers refuse any other inner type.
type NonCFrameOptional struct {
	Class    string
	Property string
	// Instance is the referent of the instance holding the value.
	Instance int32
	// Type is the type the optional holds.
	Type rbxfile.Type
}

func (err NonCFrameOptional) Error() string {
	return fmt.Sprintf("optional %s for property %s.%s in instance #%d holds a type other than CFrame", err.Type, err.Class, err.Property, err.Instance)
}

// UniqueIdOutsidePlace is a UniqueId property that cannot be written because
// only place files carry the UniqueId type.
type UniqueIdOutsidePlace struct {
	Class    string
	Property string
	// Instance is the referent of the instance holding the value.
	Instance int32
}

func (err UniqueIdOutsidePlace) Error() string {
	return fmt.Sprintf("UniqueId property %s.%s in instance #%d is written only in place files", err.Class, err.Property, err.Instance)
}

// MismatchedPropertyTypes is a property that cannot be written as one column
// because two instances of its class hold values whose types the format
// writes differently.
type MismatchedPropertyTypes struct {
	Class    string
	Property string
	// ExpectedInstance is the referent of the instance whose value set the
	// type, and Expected is that type.
	ExpectedInstance int32
	Expected         rbxfile.Type
	// FoundInstance is the referent of the instance whose value disagrees,
	// and Found is its type.
	FoundInstance int32
	Found         rbxfile.Type
}

func (err MismatchedPropertyTypes) Error() string {
	return fmt.Sprintf("mismatched types %s and %s for property %s.%s in instances #%d and #%d", err.Found, err.Expected, err.Class, err.Property, err.FoundInstance, err.ExpectedInstance)
}

// DecodeOmission is why the decoder left part of a file out of the tree it
// returns. It is the cause of the ChunkError warning that reports it.
//
//sumtype:decl
type DecodeOmission interface {
	error
	isDecodeOmission()
}

func (UnknownChunk) isDecodeOmission()                {}
func (UndecodableChunk) isDecodeOmission()            {}
func (PropertyWithoutValues) isDecodeOmission()       {}
func (SharedStringIndexOutOfRange) isDecodeOmission() {}
func (MissingChild) isDecodeOmission()                {}
func (MissingParent) isDecodeOmission()               {}
func (MissingReferenceTarget) isDecodeOmission()      {}

// MissingReferenceTarget is a Ref or Content property left out of one
// instance because the referent it holds names no instance. Reading it as an
// empty reference would replace the file's value with one it does not hold.
type MissingReferenceTarget struct {
	Class    string
	Property string
	// Instance is the referent of the instance holding the value, and
	// Target is the referent the value holds.
	Instance int32
	Target   int32
}

func (err MissingReferenceTarget) Error() string {
	return fmt.Sprintf("reference to id %d for property %s.%s in instance #%d names no instance", err.Target, err.Class, err.Property, err.Instance)
}

// UnknownChunk is a chunk left out because its signature names no chunk the
// format defines. Its bytes are kept, so writing the format model back keeps
// it.
type UnknownChunk struct {
	Signature uint32
}

func (err UnknownChunk) Error() string {
	return fmt.Sprintf("unknown chunk signature %s", sig(err.Signature))
}

// UndecodableChunk is a chunk left out because its payload could not be read,
// for Cause. Its bytes are kept, so writing the format model back keeps it.
type UndecodableChunk struct {
	Cause error
}

func (err UndecodableChunk) Error() string {
	return err.Cause.Error()
}

func (err UndecodableChunk) Unwrap() error {
	return err.Cause
}

// UnknownPropertyClass is a property chunk left out because its class ID
// names no instance chunk read before it. It is the Cause of the chunk's
// UndecodableChunk.
type UnknownPropertyClass struct {
	ClassID int32
}

func (err UnknownPropertyClass) Error() string {
	return fmt.Sprintf("class `%d` of property group is invalid or unknown", err.ClassID)
}

// PropertyWithoutValues is a property chunk left out because it ends after
// the property's name, with no value array.
type PropertyWithoutValues struct {
	Class    string
	Property string
}

func (err PropertyWithoutValues) Error() string {
	return fmt.Sprintf("no value type for property %s.%s", err.Class, err.Property)
}

// SharedStringIndexOutOfRange is a SharedString property left out of one
// instance because its index names no entry of the shared string chunk.
type SharedStringIndexOutOfRange struct {
	Class    string
	Property string
	// Instance is the referent of the instance holding the value.
	Instance int32
	// Index is the index the value holds, and Count is how many shared
	// strings the file has.
	Index uint32
	Count int
}

func (err SharedStringIndexOutOfRange) Error() string {
	return fmt.Sprintf("shared string index %d for property %s.%s in instance #%d is out of range [0,%d)", err.Index, err.Class, err.Property, err.Instance, err.Count)
}

// MissingChild is a parent link left out because its child referent names no
// instance.
type MissingChild struct {
	// Position is the link's position in the parent chunk.
	Position int
	Child    int32
}

func (err MissingChild) Error() string {
	return fmt.Sprintf("child #%d: id %d does not exist", err.Position, err.Child)
}

// MissingParent is an instance left out of the tree because its parent
// referent names no instance.
type MissingParent struct {
	// Position is the link's position in the parent chunk.
	Position int
	Child    int32
	Parent   int32
}

func (err MissingParent) Error() string {
	return fmt.Sprintf("child #%d: id %d has parent id %d, which does not exist", err.Position, err.Child, err.Parent)
}

// UnexpectedArrayType is an array inside a value array whose type ID is not
// the one its container holds, such as an optional's inner array that is not
// CFrame.
type UnexpectedArrayType struct {
	// Expected is the type ID the container holds, and Read is the one the
	// data has.
	Expected byte
	Read     byte
}

func (err UnexpectedArrayType) Error() string {
	return fmt.Sprintf("expected type %d, got %d", err.Expected, err.Read)
}

// ChunkError indicates an error that occurred within a chunk.
type ChunkError struct {
	// Index is the position of the chunk within the file.
	Index int
	// Sig is the signature of the chunk.
	Sig sig

	Cause error
}

func (err ChunkError) Error() string {
	if err.Index < 0 {
		return fmt.Sprintf("%q chunk: %s", err.Sig.String(), err.Cause.Error())
	}
	return fmt.Sprintf("#%d %q chunk: %s", err.Index, err.Sig.String(), err.Cause.Error())
}

func (err ChunkError) Unwrap() error {
	return err.Cause
}
