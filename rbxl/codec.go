package rbxl

import (
	"fmt"
	"slices"

	"github.com/robloxapi/rbxfile"
	"github.com/robloxapi/rbxfile/errors"
)

// robloxCodec implements Decoder and Encoder to emulate Roblox's internal
// codec as closely as possible.
type robloxCodec struct {
	Mode     Mode
	Defaults DefaultSupplier
}

// Reference value indicating a nil instance.
const nilInstance = -1

func chunkError(i int, c chunk, err error) error {
	return ChunkError{Index: i, Sig: c.Signature(), Cause: err}
}

// warnOmission records that the decoder left part of chunk c, at position i,
// out of the tree.
func warnOmission(errs errors.Errors, i int, c chunk, cause DecodeOmission) errors.Errors {
	return append(errs, ChunkError{Index: i, Sig: c.Signature(), Cause: cause})
}

type errBounds struct {
	Kind   string
	Index  int32
	Bounds uint32
}

func (err errBounds) Error() string {
	return fmt.Sprintf("%s %d out of bounds [0,%d]", err.Kind, err.Index, err.Bounds)
}

// countPropertiesPerClass returns how many property chunks name each class
// ID. A class with no property chunk is absent and reads as zero.
func countPropertiesPerClass(chunks []chunk) map[int32]int {
	counts := map[int32]int{}
	for _, modelChunk := range chunks {
		if property, isProperty := modelChunk.(*chunkProperty); isProperty {
			counts[property.ClassID]++
		}
	}
	return counts
}

func (c robloxCodec) Decode(model *formatModel) (root *rbxfile.Root, warn, err error) {
	if model == nil {
		panic("formatModel is nil")
	}
	var warns errors.Errors

	root = new(rbxfile.Root)

	instLookup := make(map[int32]*rbxfile.Instance, model.InstanceCount+1)
	instLookup[nilInstance] = nil

	var sharedStrings []sharedString

	// Instance chunks come before the property chunks that fill them, so the
	// counts are taken first to size each instance's property map once.
	propertyCounts := countPropertiesPerClass(model.Chunks)

loop:
	for ic, chunk := range model.Chunks {
		switch chunk := chunk.(type) {
		case *chunkInstance:
			if chunk.ClassID < 0 || uint32(chunk.ClassID) >= model.ClassCount {
				return nil, warns.Return(), chunkError(ic, chunk, errBounds{Kind: "class index", Index: chunk.ClassID, Bounds: model.ClassCount})
			}
			// No error if ClassCount > actual count.

			if chunk.IsService && len(chunk.InstanceIDs) != len(chunk.GetService) {
				return nil, warns.Return(), chunkError(ic, chunk, fmt.Errorf("GetService array length does not equal InstanceIDs array length"))
			}

			for i, ref := range chunk.InstanceIDs {
				if ref < 0 || uint32(ref) >= model.InstanceCount {
					return nil, warns.Return(), chunkError(ic, chunk, errBounds{Kind: "instance id", Index: ref, Bounds: model.InstanceCount})
				}
				// No error if InstanceCount > actual count.

				inst := rbxfile.NewInstance(chunk.ClassName, propertyCounts[chunk.ClassID])
				if _, ok := instLookup[ref]; ok {
					return nil, warns.Return(), chunkError(ic, chunk, fmt.Errorf("duplicate instance id: %d", ref))
				}

				if chunk.IsService && chunk.GetService[i] == 1 {
					inst.IsService = true
				}

				instLookup[ref] = inst
			}

			if c, ok := model.groupLookup[chunk.ClassID]; !ok || c != chunk {
				return nil, warns.Return(), chunkError(ic, chunk, fmt.Errorf("invalid class index: %d", chunk.ClassID))
			}

		case *chunkProperty:
			if chunk.ClassID < 0 || uint32(chunk.ClassID) >= model.ClassCount {
				return nil, warns.Return(), chunkError(ic, chunk, errBounds{Kind: "class index", Index: chunk.ClassID, Bounds: model.ClassCount})
			}
			// No error if TypeCount > actual count.

			// The decoder only keeps a property chunk whose ClassID its
			// groupLookup held when the chunk was read, and an instance
			// chunk is never removed from groupLookup, so this finds it.
			instChunk := model.groupLookup[chunk.ClassID]

			if chunk.Properties == nil {
				warns = warnOmission(warns, ic, chunk, PropertyWithoutValues{Class: instChunk.ClassName, Property: chunk.PropertyName})
				continue
			}

			length := chunk.Properties.Len()
			if length != len(instChunk.InstanceIDs) {
				return nil, warns.Return(), chunkError(ic, chunk, fmt.Errorf("length of properties array (%d) does not equal length of class array (%d)", length, len(instChunk.InstanceIDs)))
			}

			switch props := chunk.Properties.(type) {
			case arrayReference:
				for i, bvalue := range props {
					referent := instChunk.InstanceIDs[i]
					target, isKnown := instLookup[int32(bvalue)]
					if !isKnown {
						warns = warnOmission(warns, ic, chunk, MissingReferenceTarget{Class: instChunk.ClassName, Property: chunk.PropertyName, Instance: referent, Target: int32(bvalue)})
						continue
					}
					instLookup[referent].Properties[chunk.PropertyName] = rbxfile.ValueReference{Instance: target}
				}
			case arraySharedString:
				for i, bvalue := range props {
					referent := instChunk.InstanceIDs[i]
					if uint64(bvalue) >= uint64(len(sharedStrings)) {
						warns = warnOmission(warns, ic, chunk, SharedStringIndexOutOfRange{Class: instChunk.ClassName, Property: chunk.PropertyName, Instance: referent, Index: uint32(bvalue), Count: len(sharedStrings)})
						continue
					}
					instLookup[referent].Properties[chunk.PropertyName] = rbxfile.ValueSharedString(sharedStrings[bvalue].Value)
				}
			case arrayContentSource:
				for i, bvalue := range props {
					referent := instChunk.InstanceIDs[i]
					value := decodeValue(&bvalue).(rbxfile.ValueContentSource)
					if bvalue.SourceType == contentSourceObject {
						target, isKnown := instLookup[int32(bvalue.Object)]
						if !isKnown {
							warns = warnOmission(warns, ic, chunk, MissingReferenceTarget{Class: instChunk.ClassName, Property: chunk.PropertyName, Instance: referent, Target: int32(bvalue.Object)})
							continue
						}
						value.Object = target
					}
					instLookup[referent].Properties[chunk.PropertyName] = value
				}
			case *arrayOptional:
				for i := 0; i < length; i++ {
					inst := instLookup[instChunk.InstanceIDs[i]]
					if props.Present[i] {
						inst.Properties[chunk.PropertyName] = rbxfile.Some(decodeValue(props.Values.Get(i)))
					} else {
						inst.Properties[chunk.PropertyName] = rbxfile.None(props.Values.Type().ValueType())
					}
				}
			default:
				for i := 0; i < length; i++ {
					bvalue := props.Get(i)
					inst := instLookup[instChunk.InstanceIDs[i]]
					value := decodeValue(bvalue)
					inst.Properties[chunk.PropertyName] = value
				}
			}

		case *chunkParent:
			if chunk.Version != 0 {
				return nil, warns.Return(), chunkError(ic, chunk, fmt.Errorf("unrecognized parent link format %d", chunk.Version))
			}

			if len(chunk.Parents) != len(chunk.Children) {
				return nil, warns.Return(), chunkError(ic, chunk, errParentArray{Children: len(chunk.Children), Parent: len(chunk.Parents)})
			}

			for i, ref := range chunk.Children {
				if ref < 0 || uint32(ref) >= model.InstanceCount {
					return nil, warns.Return(), chunkError(ic, chunk, errBounds{Kind: "child id", Index: ref, Bounds: model.InstanceCount})
				}

				child := instLookup[ref]
				if child == nil {
					warns = warnOmission(warns, ic, chunk, MissingChild{Position: i, Child: ref})
					continue
				}

				if chunk.Parents[i] == nilInstance {
					root.Instances = append(root.Instances, child)
					continue
				}

				parent, ok := instLookup[chunk.Parents[i]]
				if !ok {
					warns = warnOmission(warns, ic, chunk, MissingParent{Position: i, Child: ref, Parent: chunk.Parents[i]})
					continue
				}

				parent.Children = append(parent.Children, child)
			}

		case *chunkMeta:
			if root.Metadata == nil {
				root.Metadata = make(map[string]string, len(chunk.Values))
			}
			for _, pair := range chunk.Values {
				root.Metadata[pair[0]] = pair[1]
			}

		case *chunkSharedStrings:
			// TODO: How are multiple chunks handled (overwrite or append)?
			sharedStrings = chunk.Values

		case *chunkEnd:
			break loop
		}
	}

	return root, warns.Return(), nil
}

// decodeValue converts a Value to a rbxfile.Value. Returns nil if the value
// could not be decoded.
//
// valueString is always converted to a rbxfile.ValueString.
//
// valueReference and valueSharedString, which require external information in
// order to decode, return nil.
func decodeValue(val value) rbxfile.Value {
	switch value := val.(type) {
	case *valueString:
		v := make([]byte, len(*value))
		copy(v, *value)
		// The binary format does not differentiate between the various string
		// types.
		return rbxfile.ValueString(v)

	case *valueBool:
		return rbxfile.ValueBool(*value)

	case *valueInt:
		return rbxfile.ValueInt(*value)

	case *valueFloat:
		return rbxfile.ValueFloat(*value)

	case *valueDouble:
		return rbxfile.ValueDouble(*value)

	case *valueUDim:
		return rbxfile.ValueUDim{
			Scale:  float32(value.Scale),
			Offset: int32(value.Offset),
		}

	case *valueUDim2:
		return rbxfile.ValueUDim2{
			X: rbxfile.ValueUDim{
				Scale:  float32(value.ScaleX),
				Offset: int32(value.OffsetX),
			},
			Y: rbxfile.ValueUDim{
				Scale:  float32(value.ScaleY),
				Offset: int32(value.OffsetY),
			},
		}

	case *valueRay:
		return rbxfile.ValueRay{
			Origin: rbxfile.ValueVector3{
				X: value.OriginX,
				Y: value.OriginY,
				Z: value.OriginZ,
			},
			Direction: rbxfile.ValueVector3{
				X: value.DirectionX,
				Y: value.DirectionY,
				Z: value.DirectionZ,
			},
		}

	case *valueFaces:
		return rbxfile.ValueFaces(*value)

	case *valueAxes:
		return rbxfile.ValueAxes(*value)

	case *valueBrickColor:
		return rbxfile.ValueBrickColor(*value)

	case *valueColor3:
		return rbxfile.ValueColor3{
			R: float32(value.R),
			G: float32(value.G),
			B: float32(value.B),
		}

	case *valueVector2:
		return rbxfile.ValueVector2{
			X: float32(value.X),
			Y: float32(value.Y),
		}

	case *valueVector3:
		return rbxfile.ValueVector3{
			X: float32(value.X),
			Y: float32(value.Y),
			Z: float32(value.Z),
		}

	case *valueVector2int16:
		return rbxfile.ValueVector2int16(*value)

	case *valueCFrame:
		cf := rbxfile.ValueCFrame{
			Position: rbxfile.ValueVector3{
				X: float32(value.Position.X),
				Y: float32(value.Position.Y),
				Z: float32(value.Position.Z),
			},
			Rotation: value.Rotation,
		}

		if value.Special != 0 {
			cf.Rotation = cframeSpecialMatrix[value.Special]
		}

		return cf

	case *valueCFrameQuat:
		v := value.ToCFrame()
		cf := rbxfile.ValueCFrame{
			Position: rbxfile.ValueVector3{
				X: float32(v.Position.X),
				Y: float32(v.Position.Y),
				Z: float32(v.Position.Z),
			},
			Rotation: v.Rotation,
		}

		if v.Special != 0 {
			cf.Rotation = cframeSpecialMatrix[v.Special]
		}

		return cf

	case *valueToken:
		return rbxfile.ValueToken(*value)

	case *valueReference:
		// Must be resolved elsewhere.
		return nil

	case *valueVector3int16:
		return rbxfile.ValueVector3int16(*value)

	case *valueNumberSequence:
		v := make(rbxfile.ValueNumberSequence, len(*value))
		for i, nsk := range *value {
			v[i] = rbxfile.ValueNumberSequenceKeypoint{
				Time:     nsk.Time,
				Value:    nsk.Value,
				Envelope: nsk.Envelope,
			}
		}
		return v

	case *valueColorSequence:
		v := make(rbxfile.ValueColorSequence, len(*value))
		for i, nsk := range *value {
			v[i] = rbxfile.ValueColorSequenceKeypoint{
				Time: nsk.Time,
				Value: rbxfile.ValueColor3{
					R: float32(nsk.Value.R),
					G: float32(nsk.Value.G),
					B: float32(nsk.Value.B),
				},
				Envelope: nsk.Envelope,
			}
		}
		return v

	case *valueNumberRange:
		return rbxfile.ValueNumberRange(*value)

	case *valueRect:
		return rbxfile.ValueRect{
			Min: rbxfile.ValueVector2{
				X: float32(value.Min.X),
				Y: float32(value.Min.Y),
			},
			Max: rbxfile.ValueVector2{
				X: float32(value.Max.X),
				Y: float32(value.Max.Y),
			},
		}

	case *valuePhysicalProperties:
		return rbxfile.ValuePhysicalProperties{
			CustomPhysics:      value.CustomPhysics&physicalPropertiesCustom != 0,
			Density:            value.Density,
			Friction:           value.Friction,
			Elasticity:         value.Elasticity,
			FrictionWeight:     value.FrictionWeight,
			ElasticityWeight:   value.ElasticityWeight,
			AcousticAbsorption: value.AcousticAbsorption,
		}

	case *valueColor3uint8:
		return rbxfile.ValueColor3uint8{
			R: value.R,
			G: value.G,
			B: value.B,
		}

	case *valueInt64:
		return rbxfile.ValueInt64(*value)

	case *valueSharedString:
		// Must be resolved elsewhere.
		return nil

	case *valueUniqueId:
		return rbxfile.ValueUniqueId{
			Random: int64(value.Random),
			Time:   value.Time,
			Index:  value.Index,
		}

	case *valueFont:
		return rbxfile.ValueFont{
			Family:       rbxfile.ValueContent(value.Family),
			Weight:       rbxfile.FontWeight(value.Weight),
			Style:        rbxfile.FontStyle(value.Style),
			CachedFaceId: rbxfile.ValueContent(value.CachedFaceId),
		}

	case *valueSecurityCapabilities:
		return rbxfile.ValueSecurityCapabilities(*value)

	case *valueContentSource:
		// Object must be resolved elsewhere.
		content := rbxfile.ValueContentSource{
			SourceType: rbxfile.ContentSourceType(value.SourceType),
		}
		if value.SourceType == contentSourceURI {
			content.URI = string(value.URI)
		}
		return content

	default:
		return nil
	}
}

// Encode lays out a whole tree as a format model through the same column
// model a Builder fills. A property that cannot be written as one column is
// left out with a SkippedProperty warning. An instance missing a property its
// class has is written with the default c.Defaults gives, and Encode refuses
// with a DefaultRefusal when there is none that can be written. A reference
// to an instance outside the tree is written as an empty reference.
func (c robloxCodec) Encode(root *rbxfile.Root) (model *formatModel, warn, err error) {
	if root == nil {
		return nil, nil, NilRoot{}
	}
	var warns errors.Errors

	// For RBXL, each instance in the Root is an instance in the DataModel.
	// For RBXM, each instance in the Root is an instance in the selection.
	columns := newColumnModel(c.Mode)
	scope := referenceScope{referents: instanceReferents{}}
	rows := listInstanceRows(root.Instances, nilInstance, columns.nextReferent(), scope.referents)

	// Every instance is appended before any column exists, so each column is
	// then filled in one pass over its class. The decoder allocates values
	// one property chunk at a time, so this reads them in the order they sit
	// in memory.
	for referent, instance := range rows.instances {
		columns.appendInstance(instance.ClassName, instance.IsService, rows.parents[referent], nil)
	}
	classNames := make([]string, 0, len(columns.classes))
	for className := range columns.classes {
		classNames = append(classNames, className)
	}
	slices.Sort(classNames)
	for classIndex, className := range classNames {
		referents := columns.classes[className].referents
		properties := map[string]*classProperty{}
		for _, referent := range referents {
			for property, value := range rows.instances[referent].Properties {
				held, isSeen := properties[property]
				if !isSeen {
					properties[property] = &classProperty{admission: admitFirstValue(c.Mode, className, property, referent, value), holders: 1}
					continue
				}
				held.holders++
				switch admission := held.admission.(type) {
				case columnTyped:
					switch check := admitNextValue(admission.column, className, property, referent, value).(type) {
					case valueRefused:
						held.admission = columnRefused{refusal: check.refusal}
					case valueFits:
					case nil:
					}
				// The first refusal is the one reported.
				case columnRefused:
				case nil:
				}
			}
		}
		propertyNames := make([]string, 0, len(properties))
		for property := range properties {
			propertyNames = append(propertyNames, property)
		}
		slices.Sort(propertyNames)
		for _, property := range propertyNames {
			held := properties[property]
			switch admission := held.admission.(type) {
			case columnTyped:
				var missingCell value
				if held.holders < len(referents) {
					switch check := checkDefault(c.Defaults, className, property, admission.column).(type) {
					case defaultRefused:
						return nil, warns.Return(), check.refusal
					case defaultUsable:
						missingCell = encodePropertyCell(check.value, &scope, &columns.sharedStrings)
					case nil:
					}
				}
				columns.addColumn(className, property, admission.column, func(row int) value {
					value, isPresent := rows.instances[referents[row]].Properties[property]
					if !isPresent {
						return missingCell
					}
					return encodePropertyCell(value, &scope, &columns.sharedStrings)
				}, len(referents))
			case columnRefused:
				warns = append(warns, ChunkError{Index: classIndex, Sig: sigINST, Cause: SkippedProperty{Refusal: admission.refusal}})
			case nil:
			}
		}
	}

	return formatModelFromColumns(columns, root.Metadata), warns.Return(), nil
}

// classProperty is what the values of one property of a class read so far
// say: its column admission, and how many instances hold it.
type classProperty struct {
	admission columnAdmission
	holders   int
}

// encodeValue converts a rbxfile.Value to a Value. Returns nil if the value
// could not be encoded.
//
// Because the rbxl format has only one string type, the following types are
// converted to valueString:
//
//     - rbxfile.ValueString
//     - rbxfile.ValueBinaryString
//     - rbxfile.ValueProtectedString
//     - rbxfile.ValueContent
//
// rbxfile.ValueReference and rbxfile.ValueSharedString, which require external
// information in order to encode, return nil.
func encodeValue(val rbxfile.Value) value {
	switch value := val.(type) {
	case rbxfile.ValueString:
		v := make([]byte, len(value))
		copy(v, value)
		return (*valueString)(&v)

	case rbxfile.ValueBinaryString:
		v := make([]byte, len(value))
		copy(v, value)
		return (*valueString)(&v)

	case rbxfile.ValueProtectedString:
		v := make([]byte, len(value))
		copy(v, value)
		return (*valueString)(&v)

	case rbxfile.ValueContent:
		v := make([]byte, len(value))
		copy(v, value)
		return (*valueString)(&v)

	case rbxfile.ValueBool:
		return (*valueBool)(&value)

	case rbxfile.ValueInt:
		return (*valueInt)(&value)

	case rbxfile.ValueFloat:
		return (*valueFloat)(&value)

	case rbxfile.ValueDouble:
		return (*valueDouble)(&value)

	case rbxfile.ValueUDim:
		return &valueUDim{
			Scale:  valueFloat(value.Scale),
			Offset: valueInt(value.Offset),
		}

	case rbxfile.ValueUDim2:
		return &valueUDim2{
			ScaleX:  valueFloat(value.X.Scale),
			ScaleY:  valueFloat(value.Y.Scale),
			OffsetX: valueInt(value.X.Offset),
			OffsetY: valueInt(value.Y.Offset),
		}

	case rbxfile.ValueRay:
		return &valueRay{
			OriginX:    value.Origin.X,
			OriginY:    value.Origin.Y,
			OriginZ:    value.Origin.Z,
			DirectionX: value.Direction.X,
			DirectionY: value.Direction.Y,
			DirectionZ: value.Direction.Z,
		}

	case rbxfile.ValueFaces:
		return (*valueFaces)(&value)

	case rbxfile.ValueAxes:
		return (*valueAxes)(&value)

	case rbxfile.ValueBrickColor:
		return (*valueBrickColor)(&value)

	case rbxfile.ValueColor3:
		return &valueColor3{
			R: valueFloat(value.R),
			G: valueFloat(value.G),
			B: valueFloat(value.B),
		}

	case rbxfile.ValueVector2:
		return &valueVector2{
			X: valueFloat(value.X),
			Y: valueFloat(value.Y),
		}

	case rbxfile.ValueVector3:
		return &valueVector3{
			X: valueFloat(value.X),
			Y: valueFloat(value.Y),
			Z: valueFloat(value.Z),
		}

	case rbxfile.ValueCFrame:
		cf := &valueCFrame{
			Position: valueVector3{
				X: valueFloat(value.Position.X),
				Y: valueFloat(value.Position.Y),
				Z: valueFloat(value.Position.Z),
			},
		}

		if s, ok := cframeSpecialNumber[value.Rotation]; ok {
			cf.Special = s
		} else {
			cf.Rotation = value.Rotation
		}

		return cf

	case rbxfile.ValueToken:
		return (*valueToken)(&value)

	case rbxfile.ValueReference:
		// Must be resolved elsewhere.
		return nil

	case rbxfile.ValueVector3int16:
		return (*valueVector3int16)(&value)

	case rbxfile.ValueVector2int16:
		return (*valueVector2int16)(&value)

	case rbxfile.ValueNumberSequence:
		v := make(valueNumberSequence, len(value))
		for i, nsk := range value {
			v[i] = valueNumberSequenceKeypoint{
				Time:     nsk.Time,
				Value:    nsk.Value,
				Envelope: nsk.Envelope,
			}
		}
		return &v

	case rbxfile.ValueColorSequence:
		v := make(valueColorSequence, len(value))
		for i, nsk := range value {
			v[i] = valueColorSequenceKeypoint{
				Time: nsk.Time,
				Value: valueColor3{
					R: valueFloat(nsk.Value.R),
					G: valueFloat(nsk.Value.G),
					B: valueFloat(nsk.Value.B),
				},
				Envelope: nsk.Envelope,
			}
		}
		return &v

	case rbxfile.ValueNumberRange:
		return (*valueNumberRange)(&value)

	case rbxfile.ValueRect:
		return &valueRect{
			Min: valueVector2{
				X: valueFloat(value.Min.X),
				Y: valueFloat(value.Min.Y),
			},
			Max: valueVector2{
				X: valueFloat(value.Max.X),
				Y: valueFloat(value.Max.Y),
			},
		}

	case rbxfile.ValuePhysicalProperties:
		if !value.CustomPhysics {
			return &valuePhysicalProperties{}
		}
		v := valuePhysicalProperties{
			CustomPhysics:      physicalPropertiesCustom,
			Density:            value.Density,
			Friction:           value.Friction,
			Elasticity:         value.Elasticity,
			FrictionWeight:     value.FrictionWeight,
			ElasticityWeight:   value.ElasticityWeight,
			AcousticAbsorption: value.AcousticAbsorption,
		}
		// The field is written only when it differs from the value that is
		// assumed in its absence, so that older readers accept the rest.
		if value.AcousticAbsorption != 1 {
			v.CustomPhysics |= physicalPropertiesAcoustic
		}
		return &v

	case rbxfile.ValueColor3uint8:
		return &valueColor3uint8{
			R: value.R,
			G: value.G,
			B: value.B,
		}

	case rbxfile.ValueInt64:
		return (*valueInt64)(&value)

	case rbxfile.ValueSharedString:
		// Must be resolved elsewhere.
		return nil

	case rbxfile.ValueOptional:
		// Must be resolved elsewhere.
		return nil

	case rbxfile.ValueUniqueId:
		return &valueUniqueId{
			Random: valueInt64(value.Random),
			Time:   value.Time,
			Index:  value.Index,
		}

	case rbxfile.ValueFont:
		return &valueFont{
			Family:       valueString(value.Family),
			Weight:       uint16(value.Weight),
			Style:        uint8(value.Style),
			CachedFaceId: valueString(value.CachedFaceId),
		}

	case rbxfile.ValueSecurityCapabilities:
		return (*valueSecurityCapabilities)(&value)

	case rbxfile.ValueContentSource:
		// Object must be resolved elsewhere.
		content := &valueContentSource{
			SourceType: int32(value.SourceType),
			Object:     nilInstance,
		}
		if value.SourceType == rbxfile.ContentSourceURI {
			content.URI = valueString(value.URI)
		}
		return content

	default:
		return nil
	}
}
