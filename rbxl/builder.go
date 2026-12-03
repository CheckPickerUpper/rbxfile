package rbxl

import (
	"cmp"
	"io"
	"slices"
	"strings"

	"github.com/robloxapi/rbxfile"
)

// Builder writes a binary file from instance subtrees added one at a time.
// Add moves each subtree's property values into per-class, per-property
// columns, the form the file stores them in, and keeps no reference to the
// subtree's instances, so the caller can drop each subtree once Add returns.
// Encode then writes the file from the columns. The bytes are the ones
// Encoder writes for the tree the added subtrees make, when no reference
// crosses between subtrees and both are given the same defaults.
type Builder struct {
	encoder Encoder
	columns *columnModel
}

// NewBuilder returns an empty Builder that writes in the encoder's mode and
// compression, and asks encoder.Defaults for the value of each property an
// instance lacks: one its class gained a column for after the instance was
// added, or one the instance was added without.
func NewBuilder(encoder Encoder) *Builder {
	return &Builder{encoder: encoder, columns: newColumnModel(encoder.Mode)}
}

// InstanceHandle names the root instance of a subtree a Builder added. Only
// Add makes one that a Builder accepts as a parent.
type InstanceHandle struct {
	builder  *Builder
	referent int32
}

// AddOutcome is what adding a subtree ended as. Every outcome but Added
// leaves the Builder as it was.
//
//sumtype:decl
type AddOutcome interface {
	isAddOutcome()
}

// Added is a subtree whose values are in the Builder.
type Added struct {
	// Instance names the subtree's root, for use as a later parent.
	Instance InstanceHandle
	// EmptiedReferences lists each reference that pointed outside the
	// subtree and was written as an empty reference.
	EmptiedReferences []EmptiedReference
}

// EmptiedReference is a reference written as an empty reference because its
// target is not in the subtree that holds it.
type EmptiedReference struct {
	// Instance holds the property.
	Instance *rbxfile.Instance
	Property string
	Target   *rbxfile.Instance
}

// UnknownParent is a parent handle that names no instance of this Builder:
// one from another Builder, or one not made by Add.
type UnknownParent struct {
	Parent InstanceHandle
}

// NoSubtree is an Add given no instance.
type NoSubtree struct{}

// RefusedProperty is a subtree with a property that cannot be written as
// one column with the values the Builder already holds.
type RefusedProperty struct {
	Refusal PropertyRefusal
}

// RefusedDefault is a subtree that needs a default for a class property
// that the Builder's DefaultSupplier cannot give.
type RefusedDefault struct {
	Refusal DefaultRefusal
}

func (Added) isAddOutcome()           {}
func (UnknownParent) isAddOutcome()   {}
func (NoSubtree) isAddOutcome()       {}
func (RefusedProperty) isAddOutcome() {}
func (RefusedDefault) isAddOutcome()  {}

// AddAtRoot moves subtree's instances and property values into the Builder
// at the top level of the file. A Ref or Content property pointing into the
// subtree keeps its target; one pointing outside it is written as an empty
// reference and listed in Added. An instance reached twice within the
// subtree is added once; an instance in two subtrees is added twice.
func (builder *Builder) AddAtRoot(subtree *rbxfile.Instance) AddOutcome {
	return addUnderReferent(builder, nilInstance, subtree)
}

// AddUnder is AddAtRoot with subtree placed as the last child of parent, an
// instance added earlier.
func (builder *Builder) AddUnder(parent InstanceHandle, subtree *rbxfile.Instance) AddOutcome {
	if parent.builder != builder {
		return UnknownParent{Parent: parent}
	}
	return addUnderReferent(builder, parent.referent, subtree)
}

func addUnderReferent(builder *Builder, parentReferent int32, subtree *rbxfile.Instance) AddOutcome {
	if subtree == nil {
		return NoSubtree{}
	}
	firstReferent := builder.columns.nextReferent()
	scope := referenceScope{referents: instanceReferents{}}
	rows := listInstanceRows([]*rbxfile.Instance{subtree}, parentReferent, firstReferent, scope.referents)
	return addSubtree(builder, rows, firstReferent, &scope)
}

// classPropertyKey names one property of one class.
type classPropertyKey struct {
	class    string
	property string
}

// addedColumn is a column a subtree adds to the Builder.
type addedColumn struct {
	key    classPropertyKey
	column columnType
}

// addSubtree checks each value of the subtree against its column, and each
// default the subtree needs, then writes the subtree when every check
// passed, so a refused subtree leaves the Builder as it was.
func addSubtree(builder *Builder, rows instanceRows, firstReferent int32, scope *referenceScope) AddOutcome {
	columns := builder.columns
	admissions := map[classPropertyKey]columnAdmission{}
	var addedKeys []classPropertyKey
	for i, instance := range rows.instances {
		referent := firstReferent + int32(i)
		for property, value := range instance.Properties {
			key := classPropertyKey{class: instance.ClassName, property: property}
			admission, isSeen := admissions[key]
			if !isSeen {
				admission = admissionOfColumn(columns, key)
				if _, isUntyped := admission.(columnUntyped); isUntyped {
					addedKeys = append(addedKeys, key)
				}
			}
			admission = admitPropertyValue(admission, columns.mode, key.class, key.property, referent, value)
			if refused, isRefused := admission.(columnRefused); isRefused {
				return RefusedProperty{Refusal: refused.refusal}
			}
			admissions[key] = admission
		}
	}

	added := make([]addedColumn, 0, len(addedKeys))
	addedByClass := map[string][]addedColumn{}
	for _, key := range addedKeys {
		switch admission := admissions[key].(type) {
		case columnTyped:
			column := addedColumn{key: key, column: admission.column}
			added = append(added, column)
			addedByClass[key.class] = append(addedByClass[key.class], column)
		// A refused admission returned RefusedProperty above, and every
		// listed key was admitted at least one value, so neither occurs.
		case columnRefused:
		case columnUntyped:
		case nil:
		}
	}

	// A default is needed for each instance already in the Builder when its
	// class gains a column, and for each added instance lacking a property
	// its class has.
	needed := neededDefaults{columns: map[classPropertyKey]columnType{}}
	for _, column := range added {
		if len(heldClass(columns, column.key.class).referents) > 0 {
			needed.add(column.key, column.column)
		}
	}
	for _, instance := range rows.instances {
		for _, column := range heldClass(columns, instance.ClassName).columns {
			if _, isPresent := instance.Properties[column.property]; !isPresent {
				needed.add(classPropertyKey{class: instance.ClassName, property: column.property}, column.columnType)
			}
		}
		for _, column := range addedByClass[instance.ClassName] {
			if _, isPresent := instance.Properties[column.key.property]; !isPresent {
				needed.add(column.key, column.column)
			}
		}
	}
	// Sorted, so a subtree needing several defaults it cannot get is refused
	// for the same one each time, as Encoder is.
	slices.SortFunc(needed.order, func(left, right classPropertyKey) int {
		return cmp.Or(strings.Compare(left.class, right.class), strings.Compare(left.property, right.property))
	})
	defaults := map[classPropertyKey]rbxfile.Value{}
	for _, key := range needed.order {
		switch check := checkDefault(builder.encoder.Defaults, columns.mode, key.class, key.property, needed.columns[key]).(type) {
		case defaultRefused:
			return RefusedDefault{Refusal: check.refusal}
		case defaultUsable:
			defaults[key] = check.value
		case nil:
		}
	}
	return writeSubtree(builder, rows, firstReferent, scope, added, defaults)
}

// writeSubtree writes a checked subtree into the Builder's columns: first
// the columns it adds, filled with defaults for the instances already held,
// then its instances, with defaults for the properties each lacks.
func writeSubtree(builder *Builder, rows instanceRows, firstReferent int32, scope *referenceScope, added []addedColumn, defaults map[classPropertyKey]rbxfile.Value) AddOutcome {
	columns := builder.columns
	defaultCells := make(map[classPropertyKey]value, len(defaults))
	for key, defaultValue := range defaults {
		defaultCells[key] = encodePropertyCell(defaultValue, &referenceScope{referents: instanceReferents{}}, &columns.sharedStrings)
	}
	for _, column := range added {
		columns.addColumn(column.key.class, column.key.property, column.column, func(int) value {
			return defaultCells[column.key]
		}, 0)
	}

	var emptied []EmptiedReference
	for i, instance := range rows.instances {
		columns.appendInstance(instance.ClassName, instance.IsService, rows.parents[i], func(property string, column *propertyColumn) value {
			value, isPresent := instance.Properties[property]
			if !isPresent {
				return defaultCells[classPropertyKey{class: instance.ClassName, property: property}]
			}
			before := len(scope.outside)
			cell := encodePropertyCell(value, scope, &columns.sharedStrings)
			for _, target := range scope.outside[before:] {
				emptied = append(emptied, EmptiedReference{Instance: instance, Property: property, Target: target})
			}
			return cell
		})
	}
	return Added{Instance: InstanceHandle{builder: builder, referent: firstReferent}, EmptiedReferences: emptied}
}

// neededDefaults lists the class properties that need a default, each once,
// in the order they were found.
type neededDefaults struct {
	columns map[classPropertyKey]columnType
	order   []classPropertyKey
}

func (needed *neededDefaults) add(key classPropertyKey, column columnType) {
	if _, isListed := needed.columns[key]; isListed {
		return
	}
	needed.columns[key] = column
	needed.order = append(needed.order, key)
}

// heldClass is the columns the Builder holds for a class: none when it holds
// no instance of the class. Unlike classOf, it adds nothing, so checking a
// subtree that is then refused leaves no empty class behind.
func heldClass(columns *columnModel, className string) classColumns {
	class, isKnown := columns.classes[className]
	if !isKnown {
		return classColumns{}
	}
	return *class
}

// admissionOfColumn is what the Builder's column for key says of the
// property's type: typed when the column exists, untyped otherwise.
func admissionOfColumn(columns *columnModel, key classPropertyKey) columnAdmission {
	column, hasColumn := heldClass(columns, key.class).properties[key.property]
	if !hasColumn {
		return columnUntyped{}
	}
	return columnTyped{column: column.columnType}
}

// EncodeOutcome is what writing a Builder's file ended as.
//
//sumtype:decl
type EncodeOutcome interface {
	isEncodeOutcome()
}

// Written is a file written in full, with the writer's warnings.
type Written struct {
	Warnings error
}

// NotWritten is a file whose writing failed with Cause.
type NotWritten struct {
	Cause    error
	Warnings error
}

func (Written) isEncodeOutcome()    {}
func (NotWritten) isEncodeOutcome() {}
func (NilWriter) isEncodeOutcome()  {}

// Encode writes the file the added subtrees make to w, with metadata as the
// file's metadata chunk. It leaves the Builder unchanged, so more subtrees can
// be added and the file written again.
func (builder *Builder) Encode(w io.Writer, metadata map[string]string) EncodeOutcome {
	switch w.(type) {
	case nil:
		return NilWriter{}
	}
	warnings, err := builder.encoder.encode(w, formatModelFromColumns(builder.columns, metadata), false)
	switch err.(type) {
	case nil:
		return Written{Warnings: warnings}
	}
	return NotWritten{Cause: err, Warnings: warnings}
}
