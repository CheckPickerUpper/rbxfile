package rbxl

import (
	"reflect"

	"github.com/robloxapi/rbxfile"
)

// columnModel is a file's instances held the way the binary format stores
// them: per class, the referents of its instances and one typed column per
// property with a cell for each instance, plus each instance's parent.
// Referents are assigned in the order instances are appended.
type columnModel struct {
	mode          Mode
	classes       map[string]*classColumns
	parents       []int32
	sharedStrings sharedStringTable
}

// classColumns is one class's instances and property columns.
type classColumns struct {
	referents  []int32
	getService []uint8
	isService  bool
	properties map[string]*propertyColumn
	// columns holds the same columns as properties, for walking them per
	// instance without iterating the map.
	columns []*propertyColumn
}

// propertyColumn is one property's cells, one for each instance of the class
// in referent order. The array is longer than count to leave room for the
// cells that follow; only the first count are cells.
type propertyColumn struct {
	property   string
	columnType columnType
	cells      array
	count      int
}

func newColumnModel(mode Mode) *columnModel {
	return &columnModel{
		mode:          mode,
		classes:       map[string]*classColumns{},
		sharedStrings: sharedStringTable{indexes: map[[16]byte]valueSharedString{}},
	}
}

// nextReferent is the referent the next appended instance receives.
func (model *columnModel) nextReferent() int32 {
	return int32(len(model.parents))
}

// classOf returns the columns of a class, creating them when the class has
// no instances yet.
func (model *columnModel) classOf(className string) *classColumns {
	class, isKnown := model.classes[className]
	if !isKnown {
		class = &classColumns{properties: map[string]*propertyColumn{}}
		model.classes[className] = class
	}
	return class
}

// addColumn adds a property column to a class, taking from cellFor the cell
// of each instance the class already holds, by its position in the class.
// The column has room for capacity cells before it grows.
func (model *columnModel) addColumn(className, property string, column columnType, cellFor func(row int) value, capacity int) {
	class := model.classOf(className)
	added := &propertyColumn{property: property, columnType: column, cells: resizeColumnCells(newColumnCells(column.format), max(capacity, len(class.referents)))}
	for row := range class.referents {
		appendColumnCell(added, cellFor(row))
	}
	class.properties[property] = added
	class.columns = append(class.columns, added)
}

// appendInstance adds an instance of a class under parent, taking one cell for
// each of the class's property columns from cellFor, which is not called when
// the class has no columns.
func (model *columnModel) appendInstance(className string, isService bool, parent int32, cellFor func(property string, column *propertyColumn) value) {
	class := model.classOf(className)
	class.referents = append(class.referents, model.nextReferent())
	model.parents = append(model.parents, parent)
	if model.mode == Place && isService {
		class.isService = true
		class.getService = append(class.getService, 1)
	} else {
		class.getService = append(class.getService, 0)
	}
	for _, column := range class.columns {
		appendColumnCell(column, cellFor(column.property, column))
	}
}

func newColumnCells(format typeID) array {
	if format == typeOptional {
		return &arrayOptional{Values: arrayCFrame{}, Present: arrayBool{}}
	}
	return newArray(format, 0)
}

// appendColumnCell adds one cell after a column's last cell. A nil cell in an
// optional column is an absent value.
func appendColumnCell(column *propertyColumn, cell value) {
	if column.count == column.cells.Len() {
		column.cells = resizeColumnCells(column.cells, column.count+column.count/2+8)
	}
	column.cells.Set(column.count, cell)
	column.count++
}

// columnCells is a column's cells, without the room left after them.
func columnCells(column *propertyColumn) array {
	return resizeColumnCells(column.cells, column.count)
}

// resizeColumnCells returns an array of the given length holding cells'
// leading elements: a view of cells when it is long enough, else a copy with
// zero elements after them. Every array type but arrayOptional is a slice of
// its value type, so reflect resizes any of them.
func resizeColumnCells(cells array, length int) array {
	if optional, isOptional := cells.(*arrayOptional); isOptional {
		return &arrayOptional{
			Values:  resizeSlice(optional.Values, length),
			Present: resizeSlice(optional.Present, length),
		}
	}
	slice := reflect.ValueOf(cells)
	if length <= slice.Len() {
		return slice.Slice(0, length).Interface().(array)
	}
	resized := reflect.MakeSlice(slice.Type(), length, length)
	reflect.Copy(resized, slice)
	return resized.Interface().(array)
}

// resizeSlice returns a slice of the given length holding elements' leading
// elements: a view of elements when it is long enough, else a copy with zero
// elements after them.
func resizeSlice[S ~[]E, E any](elements S, length int) S {
	if length <= len(elements) {
		return elements[:length]
	}
	resized := make(S, length)
	copy(resized, elements)
	return resized
}

// instanceRows lists a tree's instances in referent order, with each
// instance's parent referent at the same index.
type instanceRows struct {
	instances []*rbxfile.Instance
	parents   []int32
}

// listInstanceRows walks tops and their descendants depth-first, giving each
// instance the next referent from firstReferent and recording it in
// referents. The tops' parent is topParent. An instance reached twice keeps
// its first referent, and nil instances are left out.
func listInstanceRows(tops []*rbxfile.Instance, topParent, firstReferent int32, referents instanceReferents) instanceRows {
	var rows instanceRows
	var add func(instance *rbxfile.Instance, parent int32)
	add = func(instance *rbxfile.Instance, parent int32) {
		if instance == nil {
			return
		}
		if _, isListed := referents[instance]; isListed {
			return
		}
		referent := firstReferent + int32(len(rows.instances))
		referents[instance] = referent
		rows.instances = append(rows.instances, instance)
		rows.parents = append(rows.parents, parent)
		for _, child := range instance.Children {
			add(child, referent)
		}
	}
	for _, top := range tops {
		add(top, topParent)
	}
	return rows
}
