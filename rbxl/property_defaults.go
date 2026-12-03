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

// UnwritableDefault is a default that cannot be written in its property's
// column, for Refusal.
type UnwritableDefault struct {
	Class    string
	Property string
	Default  rbxfile.Value
	Refusal  PropertyRefusal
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
func (UnwritableDefault) isDefaultRefusal()         {}
func (DefaultReferencesInstance) isDefaultRefusal() {}

func (err MissingDefault) Error() string {
	return fmt.Sprintf("no default for property %s.%s, which an instance lacks", err.Class, err.Property)
}

func (err UnwritableDefault) Error() string {
	return fmt.Sprintf("default for property %s.%s cannot be written: %s", err.Class, err.Property, err.Refusal)
}

func (err UnwritableDefault) Unwrap() error {
	return err.Refusal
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
func checkDefault(supplier DefaultSupplier, mode Mode, class, property string, column columnType) defaultCheck {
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
		return defaultRefused{refusal: UnwritableDefault{Class: class, Property: property, Default: value, Refusal: UnknownPropertyType{Class: class, Property: property, Instance: nilInstance, Type: rbxfile.TypeInvalid}}}
	}
	switch admission := admitPropertyValue(columnTyped{column: column}, mode, class, property, nilInstance, value).(type) {
	case columnRefused:
		return defaultRefused{refusal: UnwritableDefault{Class: class, Property: property, Default: value, Refusal: admission.refusal}}
	case columnTyped:
	case columnUntyped:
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
