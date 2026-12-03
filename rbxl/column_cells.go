package rbxl

import (
	"github.com/robloxapi/rbxfile"
	"golang.org/x/crypto/blake2b"
)

// columnType is the type one property column holds for every instance of its
// class, with the first value that set it.
type columnType struct {
	// format is the type the column's array holds. An optional column always
	// holds CFrame values inside.
	format typeID
	// firstInstance is the referent of the instance whose value set the
	// format, and firstType is that value's type.
	firstInstance int32
	firstType     rbxfile.Type
}

// columnAdmission is what the values of one property read so far say about
// its column. A property no value has been read for has none.
//
//sumtype:decl
type columnAdmission interface {
	isColumnAdmission()
}

// columnTyped is a property whose values so far share one column type.
type columnTyped struct {
	column columnType
}

// columnRefused is a property that cannot be written as one column, for the
// first value that broke it. Its later values are not read.
type columnRefused struct {
	refusal PropertyRefusal
}

func (columnTyped) isColumnAdmission()   {}
func (columnRefused) isColumnAdmission() {}

// admitFirstValue reads the first value of a property, held by the instance
// with the given referent, and gives the column it sets.
func admitFirstValue(mode Mode, class, property string, instance int32, value rbxfile.Value) columnAdmission {
	switch value.(type) {
	case nil:
		return columnRefused{refusal: NilPropertyValue{Class: class, Property: property, Instance: instance}}
	}
	format := fromValueType(value.Type())
	if format == typeInvalid {
		return columnRefused{refusal: UnknownPropertyType{Class: class, Property: property, Instance: instance, Type: value.Type()}}
	}
	if format == typeUniqueId && mode != Place {
		return columnRefused{refusal: UniqueIdOutsidePlace{Class: class, Property: property, Instance: instance}}
	}
	switch check := checkOptionalInner(value).(type) {
	case optionalNotCFrame:
		return columnRefused{refusal: NonCFrameOptional{Class: class, Property: property, Instance: instance, Type: check.inner}}
	case optionalWritable:
	case nil:
	}
	return columnTyped{column: columnType{format: format, firstInstance: instance, firstType: value.Type()}}
}

// valueCheck is whether one more value fits a property's typed column.
//
//sumtype:decl
type valueCheck interface {
	isValueCheck()
}

// valueFits is a value the column can hold. It carries nothing, so the
// common case of one more value of the column's type allocates nothing.
type valueFits struct{}

// valueRefused is a value the column cannot hold, for refusal.
type valueRefused struct {
	refusal PropertyRefusal
}

func (valueFits) isValueCheck()    {}
func (valueRefused) isValueCheck() {}

// admitNextValue reads one more value of a property whose column is typed.
func admitNextValue(column columnType, class, property string, instance int32, value rbxfile.Value) valueCheck {
	switch value.(type) {
	case nil:
		return valueRefused{refusal: NilPropertyValue{Class: class, Property: property, Instance: instance}}
	}
	if fromValueType(value.Type()) != column.format {
		return valueRefused{refusal: MismatchedPropertyTypes{
			Class:            class,
			Property:         property,
			ExpectedInstance: column.firstInstance,
			Expected:         column.firstType,
			FoundInstance:    instance,
			Found:            value.Type(),
		}}
	}
	switch check := checkOptionalInner(value).(type) {
	case optionalNotCFrame:
		return valueRefused{refusal: NonCFrameOptional{Class: class, Property: property, Instance: instance, Type: check.inner}}
	case optionalWritable:
	case nil:
	}
	return valueFits{}
}

// optionalCheck is whether the format can hold a value as an optional.
//
//sumtype:decl
type optionalCheck interface {
	isOptionalCheck()
}

// optionalWritable is a value that is not an optional, or an optional CFrame.
type optionalWritable struct{}

// optionalNotCFrame is an optional whose inner type is not CFrame.
type optionalNotCFrame struct {
	inner rbxfile.Type
}

func (optionalWritable) isOptionalCheck()  {}
func (optionalNotCFrame) isOptionalCheck() {}

// checkOptionalInner decides whether value is an optional holding a type
// other than CFrame: type 0x1E is OptionalCoordinateFrame, whose inner array
// is always CFrame, and readers refuse any other inner type ID.
func checkOptionalInner(value rbxfile.Value) optionalCheck {
	if optional, isOptional := value.(rbxfile.ValueOptional); isOptional && fromValueType(optional.ValueType()) != typeCFrame {
		return optionalNotCFrame{inner: optional.ValueType()}
	}
	return optionalWritable{}
}

// instanceReferents maps each instance in the tree being written to its
// referent.
type instanceReferents map[*rbxfile.Instance]int32

// referenceScope is the instances the references being written can point at,
// and the instances outside it that references pointed at. Such a reference
// is written as an empty reference, as Roblox reads a reference to an
// instance that is not in the file.
type referenceScope struct {
	referents instanceReferents
	outside   []*rbxfile.Instance
}

// encodePropertyCell converts a property value to the format's value,
// resolving references through scope and interning shared strings. An absent
// optional is a nil value.
func encodePropertyCell(property rbxfile.Value, scope *referenceScope, sharedStrings *sharedStringTable) value {
	switch property := property.(type) {
	case rbxfile.ValueReference:
		referent := valueReference(scopeReferent(scope, property.Instance))
		return &referent
	case rbxfile.ValueSharedString:
		index := internSharedString(sharedStrings, property)
		return &index
	case rbxfile.ValueContentSource:
		content := encodeValue(property).(*valueContentSource)
		if property.SourceType == rbxfile.ContentSourceObject {
			content.Object = valueReference(scopeReferent(scope, property.Object))
		}
		return content
	case rbxfile.ValueOptional:
		return encodeValue(property.Value())
	}
	return encodeValue(property)
}

// scopeReferent is the referent a reference to target is written with: the
// target's referent, or the empty referent for no target or a target outside
// the scope, which is recorded.
func scopeReferent(scope *referenceScope, target *rbxfile.Instance) int32 {
	switch resolution := resolveReferent(scope.referents, target).(type) {
	case referentFound:
		return resolution.referent
	case referentOutside:
		scope.outside = append(scope.outside, resolution.instance)
	case referentNone:
	case nil:
	}
	return nilInstance
}

// referentResolution is what a referenced instance is in the tree being
// written.
//
//sumtype:decl
type referentResolution interface {
	isReferentResolution()
}

// referentFound is an instance in the tree, with its referent.
type referentFound struct {
	referent int32
}

// referentNone is a reference to no instance.
type referentNone struct{}

// referentOutside is an instance that is not in the tree.
type referentOutside struct {
	instance *rbxfile.Instance
}

func (referentFound) isReferentResolution()   {}
func (referentNone) isReferentResolution()    {}
func (referentOutside) isReferentResolution() {}

func resolveReferent(referents instanceReferents, target *rbxfile.Instance) referentResolution {
	if target == nil {
		return referentNone{}
	}
	referent, isInTree := referents[target]
	if !isInTree {
		return referentOutside{instance: target}
	}
	return referentFound{referent: referent}
}

// sharedStringTable holds each distinct shared string once, indexed in the
// order the strings were first added.
type sharedStringTable struct {
	indexes map[[16]byte]valueSharedString
	values  []sharedString
}

// internSharedString returns the table index of value, adding it when the
// table does not hold it yet. Strings are compared by the first 16 bytes of
// their BLAKE2b-256 sum.
func internSharedString(table *sharedStringTable, value rbxfile.ValueSharedString) valueSharedString {
	sum := blake2b.Sum256([]byte(value))
	var hash [16]byte
	copy(hash[:], sum[:])
	if index, isInterned := table.indexes[hash]; isInterned {
		return index
	}
	index := valueSharedString(len(table.values))
	table.indexes[hash] = index
	// Roblox writes the hash field as zeros.
	table.values = append(table.values, sharedString{Value: []byte(value)})
	return index
}
