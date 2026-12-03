package rbxl

import (
	"fmt"

	"github.com/robloxapi/rbxfile"
)

// DefaultSupplier gives the value written for an instance that lacks a
// property its class's column holds. Encoder asks it once per such class
// property in each Encode, and Builder once per such class property in each
// Add, with the column's type. Neither invents a value, since only the
// class's reflection data knows a valid one.
type DefaultSupplier interface {
	PropertyDefault(class, property string, column rbxfile.Type) DefaultAnswer
}

// DefaultAnswer is a DefaultSupplier's answer for one class property.
//
//sumtype:decl
type DefaultAnswer interface {
	isDefaultAnswer()
}

// UseDefault writes Value for each instance lacking the property.
type UseDefault struct {
	Value rbxfile.Value
}

// NoDefault is a class property the supplier has no default for.
type NoDefault struct{}

func (UseDefault) isDefaultAnswer() {}
func (NoDefault) isDefaultAnswer()  {}

// DefaultRefusal is why an instance lacking a property cannot be written.
// Encoder returns it as the cause of its error, and a Builder returns it as
// the outcome of Add.
//
//sumtype:decl
type DefaultRefusal interface {
	error
	isDefaultRefusal()
}

// MissingDefault is a class property an instance lacks, for which the
// DefaultSupplier answered NoDefault, or which had no supplier.
type MissingDefault struct {
	Class    string
	Property string
}

// NilDefault is a UseDefault whose Value is nil.
type NilDefault struct {
	Class    string
	Property string
}

// DefaultTypeMismatch is a default whose type is not the type of the
// property's column.
type DefaultTypeMismatch struct {
	Class    string
	Property string
	Column   rbxfile.Type
	Default  rbxfile.Type
}

// NonCFrameOptionalDefault is an optional default whose value type is Type,
// where the format holds only optional CFrames.
type NonCFrameOptionalDefault struct {
	Class    string
	Property string
	Type     rbxfile.Type
}

// DefaultReferencesInstance is a default whose reference points at an
// instance. A default stands for many instances, so it can only reference
// nothing.
type DefaultReferencesInstance struct {
	Class    string
	Property string
	Target   *rbxfile.Instance
}

func (MissingDefault) isDefaultRefusal()            {}
func (NilDefault) isDefaultRefusal()                {}
func (DefaultTypeMismatch) isDefaultRefusal()       {}
func (NonCFrameOptionalDefault) isDefaultRefusal()  {}
func (DefaultReferencesInstance) isDefaultRefusal() {}

func (err MissingDefault) Error() string {
	return fmt.Sprintf("no default for property %s.%s, which an instance lacks", err.Class, err.Property)
}

func (err NilDefault) Error() string {
	return fmt.Sprintf("default for property %s.%s is nil", err.Class, err.Property)
}

func (err DefaultTypeMismatch) Error() string {
	return fmt.Sprintf("default for property %s.%s is %s, where its column holds %s", err.Class, err.Property, err.Default, err.Column)
}

func (err NonCFrameOptionalDefault) Error() string {
	return fmt.Sprintf("default for property %s.%s is an optional %s, where the format holds only optional CFrames", err.Class, err.Property, err.Type)
}

func (err DefaultReferencesInstance) Error() string {
	return fmt.Sprintf("default for property %s.%s references an instance", err.Class, err.Property)
}

// defaultCheck is what checking a class property's default found.
//
//sumtype:decl
type defaultCheck interface {
	isDefaultCheck()
}

// defaultUsable is a default that can be written in the column.
type defaultUsable struct {
	value rbxfile.Value
}

// defaultRefused is a default that cannot be written, or none.
type defaultRefused struct {
	refusal DefaultRefusal
}

func (defaultUsable) isDefaultCheck()  {}
func (defaultRefused) isDefaultCheck() {}

// checkDefault asks supplier for the default of a class property whose
// column is column, and checks that it can be written there.
func checkDefault(supplier DefaultSupplier, class, property string, column columnType) defaultCheck {
	switch supplier.(type) {
	case nil:
		return defaultRefused{refusal: MissingDefault{Class: class, Property: property}}
	}
	var value rbxfile.Value
	switch answer := supplier.PropertyDefault(class, property, column.firstType).(type) {
	case UseDefault:
		value = answer.Value
	case NoDefault:
		return defaultRefused{refusal: MissingDefault{Class: class, Property: property}}
	case nil:
		return defaultRefused{refusal: MissingDefault{Class: class, Property: property}}
	}
	switch value.(type) {
	case nil:
		return defaultRefused{refusal: NilDefault{Class: class, Property: property}}
	}
	// The column's format already passed the format's own checks (a known
	// type, UniqueId only in a place), so a default of the same format can
	// be written in it.
	if fromValueType(value.Type()) != column.format {
		return defaultRefused{refusal: DefaultTypeMismatch{Class: class, Property: property, Column: column.firstType, Default: value.Type()}}
	}
	switch check := checkOptionalInner(value).(type) {
	case optionalNotCFrame:
		return defaultRefused{refusal: NonCFrameOptionalDefault{Class: class, Property: property, Type: check.inner}}
	case optionalWritable:
	case nil:
	}
	switch value := value.(type) {
	case rbxfile.ValueReference:
		if value.Instance != nil {
			return defaultRefused{refusal: DefaultReferencesInstance{Class: class, Property: property, Target: value.Instance}}
		}
	case rbxfile.ValueContentSource:
		if value.SourceType == rbxfile.ContentSourceObject && value.Object != nil {
			return defaultRefused{refusal: DefaultReferencesInstance{Class: class, Property: property, Target: value.Object}}
		}
	}
	return defaultUsable{value: value}
}
