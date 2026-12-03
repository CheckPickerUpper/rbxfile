package rbxl

import (
	"errors"
	"io"

	"github.com/robloxapi/rbxfile"
)

// Builder writes a binary file from instance subtrees added one at a time.
// Add moves each subtree's property values into per-class, per-property
// columns, the form the file stores them in, and keeps no reference to the
// subtree's instances, so the caller can drop each subtree once Add returns.
// Encode then writes the file from the columns. The bytes are the ones
// Encoder writes for the tree the added subtrees make, when that tree has no
// reference between subtrees and no property needing a default.
type Builder struct {
	encoder  Encoder
	defaults map[ClassProperty]rbxfile.Value
	columns  *columnModel
}

// ClassProperty names one property of one class.
type ClassProperty struct {
	Class    string
	Property string
}

// NewBuilder returns an empty Builder that writes in the encoder's mode and
// compression. defaults holds, for each class property, the value written for
// an instance that lacks the property: an instance added before the
// property's column existed, or one added without the property. NewBuilder
// copies defaults.
func NewBuilder(encoder Encoder, defaults map[ClassProperty]rbxfile.Value) *Builder {
	copied := make(map[ClassProperty]rbxfile.Value, len(defaults))
	for key, value := range defaults {
		copied[key] = value
	}
	return &Builder{encoder: encoder, defaults: copied, columns: newColumnModel(encoder.Mode)}
}

// InstanceHandle names the root instance of a subtree a Builder added. Only
// Add makes one that a Builder accepts as a parent.
type InstanceHandle struct {
	builder  *Builder
	referent int32
}

// Parent is where Add places a subtree.
//
//sumtype:decl
type Parent interface {
	isParent()
}

// AtRoot places a subtree at the top level of the file.
type AtRoot struct{}

// Under places a subtree as the last child of an instance added earlier.
type Under struct {
	Instance InstanceHandle
}

func (AtRoot) isParent() {}
func (Under) isParent()  {}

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

// UnknownParent is a parent that names no instance of this Builder: an
// InstanceHandle from another Builder or one not made by Add, or no parent.
type UnknownParent struct{}

// NoSubtree is an Add given no instance.
type NoSubtree struct{}

// RefusedProperty is a subtree with a property that cannot be written as
// one column with the values the Builder already holds.
type RefusedProperty struct {
	Refusal PropertyRefusal
}

// MissingDefault is a subtree that needs a default for a class property, and
// the Builder has none.
type MissingDefault struct {
	Class    string
	Property string
}

// UnwritableDefault is a default that cannot be written in its property's
// column, whose type is Column.
type UnwritableDefault struct {
	Class    string
	Property string
	Column   rbxfile.Type
	Default  rbxfile.Value
}

// DefaultReferencesInstance is a default whose reference points at an
// instance. A default stands for many instances, so it can only reference
// nothing.
type DefaultReferencesInstance struct {
	Class    string
	Property string
	Target   *rbxfile.Instance
}

func (Added) isAddOutcome()                     {}
func (UnknownParent) isAddOutcome()             {}
func (NoSubtree) isAddOutcome()                 {}
func (RefusedProperty) isAddOutcome()           {}
func (MissingDefault) isAddOutcome()            {}
func (UnwritableDefault) isAddOutcome()         {}
func (DefaultReferencesInstance) isAddOutcome() {}

// Add moves subtree's instances and property values into the Builder under
// parent. A Ref or Content property pointing into the subtree keeps its
// target; one pointing outside it is written as an empty reference and
// listed in Added. An instance reached twice within the subtree is added
// once; an instance in two subtrees is added twice.
func (builder *Builder) Add(parent Parent, subtree *rbxfile.Instance) AddOutcome {
	parentReferent := int32(nilInstance)
	switch parent := parent.(type) {
	case AtRoot:
	case Under:
		if parent.Instance.builder != builder {
			return UnknownParent{}
		}
		parentReferent = parent.Instance.referent
	case nil:
		return UnknownParent{}
	}
	if subtree == nil {
		return NoSubtree{}
	}

	columns := builder.columns
	firstReferent := columns.nextReferent()
	scope := referenceScope{referents: instanceReferents{}}
	rows := listInstanceRows([]*rbxfile.Instance{subtree}, parentReferent, firstReferent, scope.referents)

	var plan plannedSubtree
	switch planning := planSubtree(builder, rows, firstReferent).(type) {
	case plannedSubtree:
		plan = planning
	case refusedSubtree:
		return planning.outcome
	case nil:
		return NoSubtree{}
	}

	defaultCells := map[ClassProperty]value{}
	defaultCell := func(key ClassProperty) value {
		if cell, isEncoded := defaultCells[key]; isEncoded {
			return cell
		}
		cell := encodePropertyCell(builder.defaults[key], &referenceScope{referents: instanceReferents{}}, &columns.sharedStrings)
		defaultCells[key] = cell
		return cell
	}
	for _, added := range plan.addedColumns {
		columns.addColumn(added.key.Class, added.key.Property, added.column, func(int) value {
			return defaultCell(added.key)
		}, 0)
	}

	var emptied []EmptiedReference
	for i, instance := range rows.instances {
		columns.appendInstance(instance.ClassName, instance.IsService, rows.parents[i], func(property string, column *propertyColumn) value {
			value, isPresent := instance.Properties[property]
			if !isPresent {
				return defaultCell(ClassProperty{Class: instance.ClassName, Property: property})
			}
			before := len(scope.outside)
			cell := encodePropertyCell(value, &scope, &columns.sharedStrings)
			for _, target := range scope.outside[before:] {
				emptied = append(emptied, EmptiedReference{Instance: instance, Property: property, Target: target})
			}
			return cell
		})
	}
	return Added{Instance: InstanceHandle{builder: builder, referent: firstReferent}, EmptiedReferences: emptied}
}

// subtreePlan is what checking a subtree against the Builder found.
//
//sumtype:decl
type subtreePlan interface {
	isSubtreePlan()
}

// plannedSubtree is a subtree every value and needed default of which can be
// written, with the columns it adds.
type plannedSubtree struct {
	addedColumns []addedColumn
}

// refusedSubtree is a subtree the Builder refuses, with the outcome Add
// returns.
type refusedSubtree struct {
	outcome AddOutcome
}

func (plannedSubtree) isSubtreePlan() {}
func (refusedSubtree) isSubtreePlan() {}

// addedColumn is a column a subtree adds to the Builder.
type addedColumn struct {
	key    ClassProperty
	column columnType
}

// planSubtree checks each value of the subtree against its column, and each
// default the subtree needs, before anything is written.
func planSubtree(builder *Builder, rows instanceRows, firstReferent int32) subtreePlan {
	columns := builder.columns
	admissions := map[ClassProperty]columnAdmission{}
	var addedKeys []ClassProperty
	for i, instance := range rows.instances {
		referent := firstReferent + int32(i)
		for property, value := range instance.Properties {
			key := ClassProperty{Class: instance.ClassName, Property: property}
			admission, isSeen := admissions[key]
			if !isSeen {
				admission = admissionOfColumn(columns, key)
				if _, isUntyped := admission.(columnUntyped); isUntyped {
					addedKeys = append(addedKeys, key)
				}
			}
			admission = admitPropertyValue(admission, columns.mode, key.Class, key.Property, referent, value)
			if refused, isRefused := admission.(columnRefused); isRefused {
				return refusedSubtree{outcome: RefusedProperty{Refusal: refused.refusal}}
			}
			admissions[key] = admission
		}
	}

	plan := plannedSubtree{addedColumns: make([]addedColumn, 0, len(addedKeys))}
	addedByClass := map[string][]addedColumn{}
	for _, key := range addedKeys {
		typed, isTyped := admissions[key].(columnTyped)
		if !isTyped {
			continue
		}
		added := addedColumn{key: key, column: typed.column}
		plan.addedColumns = append(plan.addedColumns, added)
		addedByClass[key.Class] = append(addedByClass[key.Class], added)
	}

	// A default is needed for each instance already in the Builder when its
	// class gains a column, and for each added instance lacking a property
	// its class has.
	needed := neededDefaults{columns: map[ClassProperty]columnType{}}
	for _, added := range plan.addedColumns {
		if len(heldClass(columns, added.key.Class).referents) > 0 {
			needed.add(added.key, added.column)
		}
	}
	for _, instance := range rows.instances {
		for _, column := range heldClass(columns, instance.ClassName).columns {
			if _, isPresent := instance.Properties[column.property]; !isPresent {
				needed.add(ClassProperty{Class: instance.ClassName, Property: column.property}, column.columnType)
			}
		}
		for _, added := range addedByClass[instance.ClassName] {
			if _, isPresent := instance.Properties[added.key.Property]; !isPresent {
				needed.add(added.key, added.column)
			}
		}
	}
	for _, key := range needed.order {
		if refusal, isRefused := checkDefault(builder, key, needed.columns[key]).(refusedSubtree); isRefused {
			return refusal
		}
	}
	return plan
}

// neededDefaults lists the class properties that need a default, each once,
// in the order they were found.
type neededDefaults struct {
	columns map[ClassProperty]columnType
	order   []ClassProperty
}

func (needed *neededDefaults) add(key ClassProperty, column columnType) {
	if _, isListed := needed.columns[key]; isListed {
		return
	}
	needed.columns[key] = column
	needed.order = append(needed.order, key)
}

// checkDefault checks that the Builder has a default for key that can be
// written in its column.
func checkDefault(builder *Builder, key ClassProperty, column columnType) subtreePlan {
	defaultValue, hasDefault := builder.defaults[key]
	if !hasDefault {
		return refusedSubtree{outcome: MissingDefault{Class: key.Class, Property: key.Property}}
	}
	admission := admitPropertyValue(columnTyped{column: column}, builder.columns.mode, key.Class, key.Property, nilInstance, defaultValue)
	if _, isRefused := admission.(columnRefused); isRefused {
		return refusedSubtree{outcome: UnwritableDefault{Class: key.Class, Property: key.Property, Column: column.firstType, Default: defaultValue}}
	}
	probe := referenceScope{referents: instanceReferents{}}
	encodePropertyCell(defaultValue, &probe, &sharedStringTable{indexes: map[[16]byte]valueSharedString{}})
	if len(probe.outside) > 0 {
		return refusedSubtree{outcome: DefaultReferencesInstance{Class: key.Class, Property: key.Property, Target: probe.outside[0]}}
	}
	return plannedSubtree{}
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
func admissionOfColumn(columns *columnModel, key ClassProperty) columnAdmission {
	column, hasColumn := heldClass(columns, key.Class).properties[key.Property]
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

// Encode writes the file the added subtrees make to w, with metadata as the
// file's metadata chunk. It leaves the Builder unchanged, so more subtrees can
// be added and the file written again.
func (builder *Builder) Encode(w io.Writer, metadata map[string]string) EncodeOutcome {
	switch w.(type) {
	case nil:
		return NotWritten{Cause: errors.New("nil writer")}
	}
	warnings, err := builder.encoder.encode(w, formatModelFromColumns(builder.columns, metadata), false)
	switch err.(type) {
	case nil:
		return Written{Warnings: warnings}
	}
	return NotWritten{Cause: err, Warnings: warnings}
}
