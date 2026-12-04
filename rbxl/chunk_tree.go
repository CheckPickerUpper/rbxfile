package rbxl

import (
	"fmt"
	"io"

	"github.com/robloxapi/rbxfile"
	"github.com/robloxapi/rbxfile/errors"
)

// ChunkTree is a binary file read to its chunks, with its instance tree held
// as referents: no instance and no property value exists until Materialize or
// Property builds one. Reading it reports every warning and refusal Decode
// reports for the same bytes, and Decode is a ChunkTree with every instance
// materialized at once.
type ChunkTree struct {
	metadata map[string]string
	classes  []treeClass
	// classOf is the class that created each referent, as an index into
	// classes, or noClass for a referent no instance chunk created; rowOf is
	// the referent's row in that class's instance chunk.
	classOf []int32
	rowOf   []int32
	// The children of referent r are childList[childStart[r]:childStart[r+1]],
	// in the order the parent chunks link them.
	childStart []int32
	childList  []int32
	roots      []int32
}

// noClass marks a referent no instance chunk created.
const noClass = -1

// treeClass is one class's instance chunk, its position among the file's
// chunks, how many property chunks name it, and its property columns in file
// order.
type treeClass struct {
	chunk            *chunkInstance
	position         int
	propertyCapacity int
	columns          []treeColumn
}

// treeColumn is one property chunk, its position among the file's chunks, and
// the shared strings the file had read when the chunk was reached, which are
// the ones its values index.
type treeColumn struct {
	chunk         *chunkProperty
	position      int
	sharedStrings []sharedString
}

// XMLHasNoChunks is an XML file given to DecodeTree, which reads only the
// binary format's chunks.
type XMLHasNoChunks struct{}

func (XMLHasNoChunks) Error() string { return "an XML file has no chunks to read as a chunk tree" }

// DecodeTree reads a binary file as a ChunkTree, with the warnings and
// refusals Decode gives for it. An XML file is refused as XMLHasNoChunks.
func (d Decoder) DecodeTree(r io.Reader) (tree *ChunkTree, warn, err error) {
	if r == nil {
		return nil, nil, NilReader{}
	}
	model, xml, w, err := d.decode(r, false)
	warn = errors.Union(warn, w)
	if err != nil {
		return nil, warn, err
	}
	if xml != nil {
		return nil, warn, XMLHasNoChunks{}
	}
	tree, w, err = readChunkTree(model)
	warn = errors.Union(warn, w)
	if err != nil {
		return nil, warn, err
	}
	return tree, warn, nil
}

// treeReading is the state of a chunk tree while its chunks are read in file
// order: what has been created and linked so far.
type treeReading struct {
	model         *formatModel
	tree          *ChunkTree
	classIndex    map[*chunkInstance]int32
	sharedStrings []sharedString
	links         []treeLink
	warns         errors.Errors
}

// treeLink is one child linked under a parent, in parent chunk order.
type treeLink struct {
	parent int32
	child  int32
}

// readChunkTree reads a format model's chunks in file order, making the
// checks and reporting the omissions Decode does when it builds every
// instance as it goes.
func readChunkTree(model *formatModel) (*ChunkTree, error, error) {
	if model == nil {
		panic("formatModel is nil")
	}
	classOf := make([]int32, model.InstanceCount)
	for referent := range classOf {
		classOf[referent] = noClass
	}
	reading := &treeReading{
		model:      model,
		tree:       &ChunkTree{classOf: classOf, rowOf: make([]int32, model.InstanceCount)},
		classIndex: map[*chunkInstance]int32{},
	}
	propertyCounts := countPropertiesPerClass(model.Chunks)

loop:
	for ic, chunk := range model.Chunks {
		var refused error
		switch chunk := chunk.(type) {
		case *chunkInstance:
			refused = reading.instances(ic, chunk, propertyCounts[chunk.ClassID])
		case *chunkProperty:
			refused = reading.property(ic, chunk)
		case *chunkParent:
			refused = reading.parents(ic, chunk)
		case *chunkMeta:
			if reading.tree.metadata == nil {
				reading.tree.metadata = make(map[string]string, len(chunk.Values))
			}
			for _, pair := range chunk.Values {
				reading.tree.metadata[pair[0]] = pair[1]
			}
		case *chunkSharedStrings:
			// TODO: How are multiple chunks handled (overwrite or append)?
			reading.sharedStrings = chunk.Values
		case *chunkEnd:
			break loop
		}
		if refused != nil {
			return nil, reading.warns.Return(), refused
		}
	}
	reading.tree.linkChildren(reading.links)
	return reading.tree, reading.warns.Return(), nil
}

func (reading *treeReading) created(referent int32) bool {
	return referent >= 0 && int(referent) < len(reading.tree.classOf) && reading.tree.classOf[referent] != noClass
}

func (reading *treeReading) instances(ic int, chunk *chunkInstance, propertyCapacity int) error {
	model := reading.model
	if chunk.ClassID < 0 || uint32(chunk.ClassID) >= model.ClassCount {
		return chunkError(ic, chunk, errBounds{Kind: "class index", Index: chunk.ClassID, Bounds: model.ClassCount})
	}
	// No error if ClassCount > actual count.

	if chunk.IsService && len(chunk.InstanceIDs) != len(chunk.GetService) {
		return chunkError(ic, chunk, fmt.Errorf("GetService array length does not equal InstanceIDs array length"))
	}

	class := int32(len(reading.tree.classes))
	for i, ref := range chunk.InstanceIDs {
		if ref < 0 || uint32(ref) >= model.InstanceCount {
			return chunkError(ic, chunk, errBounds{Kind: "instance id", Index: ref, Bounds: model.InstanceCount})
		}
		// No error if InstanceCount > actual count.

		if reading.created(ref) {
			return chunkError(ic, chunk, fmt.Errorf("duplicate instance id: %d", ref))
		}
		reading.tree.classOf[ref] = class
		reading.tree.rowOf[ref] = int32(i)
	}

	if c, ok := model.groupLookup[chunk.ClassID]; !ok || c != chunk {
		return chunkError(ic, chunk, fmt.Errorf("invalid class index: %d", chunk.ClassID))
	}
	reading.classIndex[chunk] = class
	reading.tree.classes = append(reading.tree.classes, treeClass{chunk: chunk, position: ic, propertyCapacity: propertyCapacity})
	return nil
}

func (reading *treeReading) property(ic int, chunk *chunkProperty) error {
	model := reading.model
	if chunk.ClassID < 0 || uint32(chunk.ClassID) >= model.ClassCount {
		return chunkError(ic, chunk, errBounds{Kind: "class index", Index: chunk.ClassID, Bounds: model.ClassCount})
	}
	// No error if TypeCount > actual count.

	// The decoder only keeps a property chunk whose ClassID its groupLookup
	// held when the chunk was read, and an instance chunk is never removed
	// from groupLookup, so this finds it.
	instChunk := model.groupLookup[chunk.ClassID]

	if chunk.Properties == nil {
		reading.warns = warnOmission(reading.warns, ic, chunk, PropertyWithoutValues{Class: instChunk.ClassName, Property: chunk.PropertyName})
		return nil
	}

	length := chunk.Properties.Len()
	if length != len(instChunk.InstanceIDs) {
		return chunkError(ic, chunk, fmt.Errorf("length of properties array (%d) does not equal length of class array (%d)", length, len(instChunk.InstanceIDs)))
	}

	// A value Materialize leaves out is reported here, once, in the order
	// Decode reports it.
	switch props := chunk.Properties.(type) {
	case arrayReference:
		for i, bvalue := range props {
			if target := int32(bvalue); target != nilInstance && !reading.created(target) {
				reading.warns = warnOmission(reading.warns, ic, chunk, MissingReferenceTarget{Class: instChunk.ClassName, Property: chunk.PropertyName, Instance: instChunk.InstanceIDs[i], Target: target})
			}
		}
	case arraySharedString:
		for i, bvalue := range props {
			if uint64(bvalue) >= uint64(len(reading.sharedStrings)) {
				reading.warns = warnOmission(reading.warns, ic, chunk, SharedStringIndexOutOfRange{Class: instChunk.ClassName, Property: chunk.PropertyName, Instance: instChunk.InstanceIDs[i], Index: uint32(bvalue), Count: len(reading.sharedStrings)})
			}
		}
	case arrayContentSource:
		for i, bvalue := range props {
			if target := int32(bvalue.Object); bvalue.SourceType == contentSourceObject && target != nilInstance && !reading.created(target) {
				reading.warns = warnOmission(reading.warns, ic, chunk, MissingReferenceTarget{Class: instChunk.ClassName, Property: chunk.PropertyName, Instance: instChunk.InstanceIDs[i], Target: target})
			}
		}
	}

	class := &reading.tree.classes[reading.classIndex[instChunk]]
	class.columns = append(class.columns, treeColumn{chunk: chunk, position: ic, sharedStrings: reading.sharedStrings})
	return nil
}

func (reading *treeReading) parents(ic int, chunk *chunkParent) error {
	if chunk.Version != 0 {
		return chunkError(ic, chunk, fmt.Errorf("unrecognized parent link format %d", chunk.Version))
	}

	if len(chunk.Parents) != len(chunk.Children) {
		return chunkError(ic, chunk, errParentArray{Children: len(chunk.Children), Parent: len(chunk.Parents)})
	}

	for i, ref := range chunk.Children {
		if ref < 0 || uint32(ref) >= reading.model.InstanceCount {
			return chunkError(ic, chunk, errBounds{Kind: "child id", Index: ref, Bounds: reading.model.InstanceCount})
		}

		if !reading.created(ref) {
			reading.warns = warnOmission(reading.warns, ic, chunk, MissingChild{Position: i, Child: ref})
			continue
		}

		parent := chunk.Parents[i]
		if parent == nilInstance {
			reading.tree.roots = append(reading.tree.roots, ref)
			continue
		}

		if !reading.created(parent) {
			reading.warns = warnOmission(reading.warns, ic, chunk, MissingParent{Position: i, Child: ref, Parent: parent})
			continue
		}

		reading.links = append(reading.links, treeLink{parent: parent, child: ref})
	}
	return nil
}

// linkChildren lays out every parent's children in link order.
func (tree *ChunkTree) linkChildren(links []treeLink) {
	tree.childStart = make([]int32, len(tree.classOf)+1)
	for _, link := range links {
		tree.childStart[link.parent+1]++
	}
	for referent := range tree.classOf {
		tree.childStart[referent+1] += tree.childStart[referent]
	}
	filled := make([]int32, len(tree.classOf))
	tree.childList = make([]int32, len(links))
	for _, link := range links {
		tree.childList[tree.childStart[link.parent]+filled[link.parent]] = link.child
		filled[link.parent]++
	}
}

func (tree *ChunkTree) children(referent int32) []int32 {
	return tree.childList[tree.childStart[referent]:tree.childStart[referent+1]]
}

// createdBefore reports whether an instance chunk before the chunk at
// position created target, which is when Decode had built it by then.
func (tree *ChunkTree) createdBefore(target int32, position int) bool {
	if target < 0 || int(target) >= len(tree.classOf) || tree.classOf[target] == noClass {
		return false
	}
	return tree.classes[tree.classOf[target]].position < position
}

// Metadata is the file's metadata, or nil when it has none.
func (tree *ChunkTree) Metadata() map[string]string { return tree.metadata }

// TreeInstance is one instance of a ChunkTree, by its referent.
type TreeInstance struct {
	tree     *ChunkTree
	referent int32
}

// Roots is each top-level instance, in the order the file links them.
func (tree *ChunkTree) Roots() []TreeInstance { return tree.instances(tree.roots) }

func (tree *ChunkTree) instances(referents []int32) []TreeInstance {
	instances := make([]TreeInstance, len(referents))
	for i, referent := range referents {
		instances[i] = TreeInstance{tree: tree, referent: referent}
	}
	return instances
}

// ClassName is the instance's class.
func (instance TreeInstance) ClassName() string {
	return instance.tree.classes[instance.tree.classOf[instance.referent]].chunk.ClassName
}

// Children is the instance's children, in the order the file links them.
func (instance TreeInstance) Children() []TreeInstance {
	return instance.tree.instances(instance.tree.children(instance.referent))
}

// Property is one property's value as the instance materialized alone would
// hold it: a Ref or Content value reads with an empty target, since no other
// instance is built. It is absent when the instance holds no value for it.
func (instance TreeInstance) Property(name string) (rbxfile.Value, bool) {
	found, held := rbxfile.Value(nil), false
	for _, column := range instance.tree.classOfReferent(instance.referent).columns {
		if column.chunk.PropertyName != name {
			continue
		}
		if value, read := instance.tree.cell(column, instance.referent, aloneReach{}); read {
			found, held = value, true
		}
	}
	return found, held
}
