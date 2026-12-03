package rbxl

import (
	"slices"
	"strings"
)

// formatModelFromColumns lays out a column model's chunks in the order Roblox
// writes them: metadata, shared strings, one instance chunk per class sorted
// by class name, each class's property chunks sorted by property name, the
// parent chunk and the end chunk. It reads the column model and does not
// change it.
func formatModelFromColumns(columns *columnModel, metadata map[string]string) *formatModel {
	classNames := make([]string, 0, len(columns.classes))
	for className := range columns.classes {
		classNames = append(classNames, className)
	}
	slices.Sort(classNames)

	order := sharedStringOrder{finalIndexes: make([]valueSharedString, len(columns.sharedStrings.values))}
	for provisional := range order.finalIndexes {
		order.finalIndexes[provisional] = unorderedSharedString
	}

	instanceChunks := make([]chunk, 0, len(classNames))
	var propertyChunks []chunk
	for classID, className := range classNames {
		class := columns.classes[className]
		instanceChunks = append(instanceChunks, &chunkInstance{
			compressed:  true,
			ClassID:     int32(classID),
			ClassName:   className,
			IsService:   class.isService,
			InstanceIDs: class.referents,
			GetService:  class.getService,
		})

		propertyNames := make([]string, 0, len(class.properties))
		for property := range class.properties {
			propertyNames = append(propertyNames, property)
		}
		slices.Sort(propertyNames)
		for _, property := range propertyNames {
			cells := columnCells(class.properties[property])
			if sharedStrings, isSharedStrings := cells.(arraySharedString); isSharedStrings {
				cells = orderSharedStrings(sharedStrings, &columns.sharedStrings, &order)
			}
			propertyChunks = append(propertyChunks, &chunkProperty{
				compressed:   true,
				ClassID:      int32(classID),
				PropertyName: property,
				Properties:   cells,
			})
		}
	}

	model := &formatModel{
		ClassCount:    uint32(len(classNames)),
		InstanceCount: uint32(len(columns.parents)),
		Chunks:        make([]chunk, 0, len(instanceChunks)+len(propertyChunks)+4),
	}
	if len(metadata) > 0 {
		values := make([][2]string, 0, len(metadata))
		for key, value := range metadata {
			values = append(values, [2]string{key, value})
		}
		slices.SortFunc(values, func(left, right [2]string) int {
			return strings.Compare(left[0], right[0])
		})
		model.Chunks = append(model.Chunks, &chunkMeta{compressed: true, Values: values})
	}
	if len(order.values) > 0 {
		model.Chunks = append(model.Chunks, &chunkSharedStrings{compressed: true, Values: order.values})
	}
	model.Chunks = append(model.Chunks, instanceChunks...)
	model.Chunks = append(model.Chunks, propertyChunks...)
	model.Chunks = append(model.Chunks, parentChunkFromLinks(columns.parents))
	model.Chunks = append(model.Chunks, &chunkEnd{compressed: false, Content: []byte("</roblox>")})
	return model
}

// unorderedSharedString marks a shared string no written cell has reached.
const unorderedSharedString = ^valueSharedString(0)

// sharedStringOrder numbers shared strings in the order the written property
// chunks first reach them, which is the order Roblox gives them.
type sharedStringOrder struct {
	// finalIndexes maps a string's table index to its written index.
	finalIndexes []valueSharedString
	values       []sharedString
}

// orderSharedStrings returns a copy of cells holding written indexes, giving
// each string not reached before the next written index.
func orderSharedStrings(cells arraySharedString, table *sharedStringTable, order *sharedStringOrder) arraySharedString {
	ordered := make(arraySharedString, len(cells))
	for i, provisional := range cells {
		final := order.finalIndexes[provisional]
		if final == unorderedSharedString {
			final = valueSharedString(len(order.values))
			order.finalIndexes[provisional] = final
			order.values = append(order.values, table.values[provisional])
		}
		ordered[i] = final
	}
	return ordered
}

// parentChunkFromLinks writes each instance's parent link in post-order:
// every instance after its children, siblings in referent order, and the
// top-level instances in referent order.
func parentChunkFromLinks(parents []int32) *chunkParent {
	count := len(parents)
	// childStart[p] to childStart[p+1] spans p's children within children.
	childStart := make([]int32, count+1)
	var tops []int32
	for referent, parent := range parents {
		if parent == nilInstance {
			tops = append(tops, int32(referent))
			continue
		}
		childStart[parent+1]++
	}
	for referent := 0; referent < count; referent++ {
		childStart[referent+1] += childStart[referent]
	}
	children := make([]int32, count-len(tops))
	filled := slices.Clone(childStart[:count])
	for referent, parent := range parents {
		if parent == nilInstance {
			continue
		}
		children[filled[parent]] = int32(referent)
		filled[parent]++
	}

	chunk := &chunkParent{
		compressed: true,
		Children:   make([]int32, 0, count),
		Parents:    make([]int32, 0, count),
	}
	type visit struct {
		referent  int32
		nextChild int32
	}
	var stack []visit
	for _, top := range tops {
		stack = append(stack, visit{referent: top, nextChild: childStart[top]})
		for len(stack) > 0 {
			current := &stack[len(stack)-1]
			if current.nextChild < childStart[current.referent+1] {
				child := children[current.nextChild]
				current.nextChild++
				stack = append(stack, visit{referent: child, nextChild: childStart[child]})
				continue
			}
			chunk.Children = append(chunk.Children, current.referent)
			chunk.Parents = append(chunk.Parents, parents[current.referent])
			stack = stack[:len(stack)-1]
		}
	}
	return chunk
}
