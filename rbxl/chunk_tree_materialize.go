package rbxl

import (
	"github.com/robloxapi/rbxfile"
)

// Materialized is an instance subtree built from a ChunkTree, and each Ref or
// Content value in it whose target is outside the subtree, which it holds as
// an empty target.
type Materialized struct {
	Instance          *rbxfile.Instance
	OutsideReferences []OutsideReference
}

// OutsideReference is a Ref or Content value whose target the subtree does
// not hold: the instance holding it, the property, and the target's referent.
type OutsideReference struct {
	Instance *rbxfile.Instance
	Property string
	Target   int32
}

// Materialize builds the instance and every instance under it, with the
// properties and children Decode gives them. A reference to an instance
// outside the subtree holds an empty target and is listed in the result.
func (instance TreeInstance) Materialize() Materialized {
	building := materialization{tree: instance.tree, built: map[int32]*rbxfile.Instance{}, outside: nil}
	order := []int32{}
	pending := []int32{instance.referent}
	for len(pending) > 0 {
		referent := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if _, built := building.built[referent]; built {
			continue
		}
		building.built[referent] = building.newInstance(referent)
		order = append(order, referent)
		pending = append(pending, instance.tree.children(referent)...)
	}
	building.fill(order)
	return Materialized{Instance: building.built[instance.referent], OutsideReferences: building.outside}
}

// materializeAll builds every instance the file created, as Decode returns
// them.
func (tree *ChunkTree) materializeAll() *rbxfile.Root {
	building := materialization{tree: tree, built: make(map[int32]*rbxfile.Instance, len(tree.classOf)), outside: nil}
	order := make([]int32, 0, len(tree.classOf))
	for referent, class := range tree.classOf {
		if class != noClass {
			building.built[int32(referent)] = building.newInstance(int32(referent))
			order = append(order, int32(referent))
		}
	}
	building.fill(order)
	root := &rbxfile.Root{Instances: make([]*rbxfile.Instance, 0, len(tree.roots)), Metadata: tree.metadata}
	for _, referent := range tree.roots {
		root.Instances = append(root.Instances, building.built[referent])
	}
	if len(root.Instances) == 0 {
		root.Instances = nil
	}
	return root
}

// materialization is the instances being built from a chunk tree, by
// referent, and the references found pointing outside them.
type materialization struct {
	tree    *ChunkTree
	built   map[int32]*rbxfile.Instance
	outside []OutsideReference
}

func (tree *ChunkTree) classOfReferent(referent int32) *treeClass {
	return &tree.classes[tree.classOf[referent]]
}

func (building *materialization) newInstance(referent int32) *rbxfile.Instance {
	class := building.tree.classOfReferent(referent)
	instance := rbxfile.NewInstance(class.chunk.ClassName, class.propertyCapacity)
	row := building.tree.rowOf[referent]
	if class.chunk.IsService && class.chunk.GetService[row] == 1 {
		instance.IsService = true
	}
	return instance
}

// fill gives each built instance its children and properties.
func (building *materialization) fill(order []int32) {
	for _, referent := range order {
		instance := building.built[referent]
		for _, child := range building.tree.children(referent) {
			instance.Children = append(instance.Children, building.built[child])
		}
		reach := subtreeReach{building: building, holder: instance}
		for _, column := range building.tree.classOfReferent(referent).columns {
			if value, read := building.tree.cell(column, referent, reach); read {
				instance.Properties[column.chunk.PropertyName] = value
			}
		}
	}
}

// cell is the value the column holds for referent, as Decode reads it, or
// not read when Decode leaves it out; readChunkTree reported each of those.
// reach resolves each reference the cell holds.
func (tree *ChunkTree) cell(column treeColumn, referent int32, reach referenceReach) (rbxfile.Value, bool) {
	row := int(tree.rowOf[referent])
	switch props := column.chunk.Properties.(type) {
	case arrayReference:
		target, known := tree.target(column, int32(props[row]), reach)
		if !known {
			return nil, false
		}
		return rbxfile.ValueReference{Instance: target}, true
	case arraySharedString:
		index := props[row]
		if uint64(index) >= uint64(len(column.sharedStrings)) {
			return nil, false
		}
		return rbxfile.ValueSharedString(column.sharedStrings[index].Value), true
	case arrayContentSource:
		bvalue := props[row]
		value := decodeValue(&bvalue).(rbxfile.ValueContentSource)
		if bvalue.SourceType == contentSourceObject {
			target, known := tree.target(column, int32(bvalue.Object), reach)
			if !known {
				return nil, false
			}
			value.Object = target
		}
		return value, true
	case *arrayOptional:
		if props.Present[row] {
			return rbxfile.Some(decodeValue(props.Values.Get(row))), true
		}
		return rbxfile.None(props.Values.Type().ValueType()), true
	default:
		return decodeValue(props.Get(row)), true
	}
}

// target is the instance a reference in column points at: none for the empty
// referent, unknown for a referent no instance chunk before the column
// created, and otherwise what reach resolves it to.
func (tree *ChunkTree) target(column treeColumn, target int32, reach referenceReach) (*rbxfile.Instance, bool) {
	if target == nilInstance {
		return nil, true
	}
	if !tree.createdBefore(target, column.position) {
		return nil, false
	}
	return reach.resolve(column, target), true
}

// referenceReach resolves a reference to an instance the file created.
type referenceReach interface {
	resolve(column treeColumn, target int32) *rbxfile.Instance
}

// subtreeReach resolves a reference held by holder, an instance being built:
// to the built target, or to an empty target recorded as outside the subtree.
type subtreeReach struct {
	building *materialization
	holder   *rbxfile.Instance
}

// aloneReach resolves every reference to an empty target, for a property read
// from an instance with nothing else built.
type aloneReach struct{}

func (reach subtreeReach) resolve(column treeColumn, target int32) *rbxfile.Instance {
	if instance, built := reach.building.built[target]; built {
		return instance
	}
	reach.building.outside = append(reach.building.outside, OutsideReference{Instance: reach.holder, Property: column.chunk.PropertyName, Target: target})
	return nil
}

func (aloneReach) resolve(treeColumn, int32) *rbxfile.Instance { return nil }
