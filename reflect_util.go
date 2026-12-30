package httpdispatcher

import (
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cast"
)

// 添加全局缓存
var (
	typeCache    = make(map[reflect.Type]map[string][]reflectFieldInfo)
	typeCacheMux sync.RWMutex
)

func getTypeCacheOrStore(t reflect.Type, tv reflect.Value, tagName string) []reflectFieldInfo {
	typeCacheMux.RLock()
	v := typeCache[t][tagName]
	typeCacheMux.RUnlock()
	if len(v) > 0 {
		return v
	}
	// 首次访问，构建缓存
	fields := make([]reflectFieldInfo, 0, tv.NumField())
	var processFields func(reflect.Type, []int)
	processFields = func(typ reflect.Type, parentIndex []int) {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			// 处理匿名结构体字段
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				processFields(field.Type, append(parentIndex, i))
				continue
			}
			tag := strings.Split(field.Tag.Get(tagName), ",")[0]
			if tag == "" || tag == "-" {
				continue
			}
			currentIndex := append(parentIndex, i)
			fields = append(fields, reflectFieldInfo{
				fieldIndex: currentIndex,
				fieldName:  tag,
				fieldType:  field.Type.Kind(),
			})
		}
	}

	processFields(t, []int{})

	typeCacheMux.Lock()
	if typeCache[t] == nil {
		typeCache[t] = make(map[string][]reflectFieldInfo)
	}
	typeCache[t][tagName] = fields
	typeCacheMux.Unlock()
	return fields
}

type reflectFieldInfo struct {
	fieldIndex []int
	fieldName  string
	fieldType  reflect.Kind
}

func CopyFields(from interface{}, to interface{}) {
	fromVal := reflect.ValueOf(from).Elem()
	toVal := reflect.ValueOf(to).Elem()
	// 处理指针类型
	if fromVal.Kind() == reflect.Pointer {
		fromVal = fromVal.Elem()
	}
	if toVal.Kind() == reflect.Pointer {
		toVal = toVal.Elem()
	}
	if fromVal.Kind() != reflect.Struct || toVal.Kind() != reflect.Struct {
		return
	}

	fromFields := getTypeCacheOrStore(fromVal.Type(), fromVal, "json")
	toFields := getTypeCacheOrStore(toVal.Type(), toVal, "json")

	toFieldMap := make(map[string]reflectFieldInfo)
	for _, field := range toFields {
		toFieldMap[field.fieldName] = field
	}
	for _, fromField := range fromFields {
		if toField, ok := toFieldMap[fromField.fieldName]; ok {
			fromFieldVal := fromVal.FieldByIndex(fromField.fieldIndex)
			toFieldVal := toVal.FieldByIndex(toField.fieldIndex)

			if fromFieldVal.Type() == toFieldVal.Type() && !fromFieldVal.IsZero() && toFieldVal.IsZero() {
				toFieldVal.Set(fromFieldVal)
			}
		}
	}
}

func loadStringValue(h reflect.Value, fields []reflectFieldInfo, read func(k string) string) {
	// 使用缓存快速处理
	for _, info := range fields {
		hv := read(info.fieldName)
		if hv == "" {
			continue
		}

		fieldValue := h.FieldByIndex(info.fieldIndex)
		// 根据字段类型设置值（Uint 族必须走 SetUint：SetInt 在无符号字段上是
		// reflect panic，GET query 绑定即 500）
		switch info.fieldType {
		case reflect.String:
			fieldValue.SetString(hv)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fieldValue.SetInt(cast.ToInt64(hv))
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			fieldValue.SetUint(cast.ToUint64(hv))
		case reflect.Bool:
			fieldValue.SetBool(cast.ToBool(hv))
		case reflect.Float64, reflect.Float32:
			fieldValue.SetFloat(cast.ToFloat64(hv))
		default:
		}
	}
}

// InjectFieldByTag 通用字段注入方法，根据指定 tag 注入字段值
func InjectFieldByTag(inputPtr interface{}, tagName string, value interface{}) {
	inputValue := reflect.ValueOf(inputPtr)
	if inputValue.Kind() != reflect.Pointer {
		return
	}

	inputElem := inputValue.Elem()
	if inputElem.Kind() != reflect.Struct {
		return
	}

	// 使用缓存获取字段信息
	typ := inputElem.Type()
	fields := getTypeCacheOrStore(typ, inputElem, "json")

	// 查找指定的字段（json tag）
	for _, field := range fields {
		if field.fieldName == tagName {
			targetField := inputElem.FieldByIndex(field.fieldIndex)
			if targetField.IsValid() && targetField.CanSet() {
				valueReflect := reflect.ValueOf(value)
				// 检查类型是否匹配
				if valueReflect.Type().AssignableTo(targetField.Type()) {
					// 设置字段值
					targetField.Set(valueReflect)
					return
				}
			}
		}
	}
}

// parseBoolFlexible 解析布尔字符串，支持多种格式，返回值和是否成功标记
func parseBoolFlexible(str string) (bool, bool) {
	s := strings.ToLower(strings.TrimSpace(str))
	switch s {
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	default:
		b, err := strconv.ParseBool(str)
		if err != nil {
			return false, false
		}
		return b, true
	}
}

// setDefaultFromStringIfZero 在字段为零值时，从字符串设置默认值（支持基础类型与其指针）
func setDefaultFromStringIfZero(f reflect.Value, s string) {
	if !f.CanSet() {
		return
	}

	// 指针类型特殊处理
	if f.Kind() == reflect.Pointer {
		elem := f.Type().Elem()
		elemKind := elem.Kind()
		// 仅在指针为 nil 时为数值/布尔指针设置默认值；字符串指针在 nil 或空串时设置默认值
		if f.IsNil() {
			f.Set(reflect.New(elem))
			fv := f.Elem()
			switch elemKind {
			case reflect.String:
				fv.SetString(s)
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				if iv, err := strconv.ParseInt(s, 10, 64); err == nil {
					fv.SetInt(iv)
				}
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				if uv, err := strconv.ParseUint(s, 10, 64); err == nil {
					fv.SetUint(uv)
				}
			case reflect.Float32, reflect.Float64:
				if fv64, err := strconv.ParseFloat(s, 64); err == nil {
					fv.SetFloat(fv64)
				}
			case reflect.Bool:
				if bv, ok := parseBoolFlexible(s); ok {
					fv.SetBool(bv)
				}
			case reflect.Struct:
				// 结构体指针递归由上层进行
			default:
				// 其他类型不支持，忽略
			}
			return
		}
		// 指针非 nil：仅对字符串指针在空串时应用默认值，其它类型保持现值
		fv := f.Elem()
		switch elemKind {
		case reflect.String:
			if fv.String() == "" {
				fv.SetString(s)
			}
		case reflect.Struct:
			// 结构体指针递归由上层进行
		default:
			// 数值/布尔等保持现值，不覆盖显式传入
		}
		return
	}

	// 非指针类型：仅当零值时设置
	if !f.IsZero() {
		return
	}
	switch f.Kind() {
	case reflect.String:
		f.SetString(s)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if iv, err := strconv.ParseInt(s, 10, 64); err == nil {
			f.SetInt(iv)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if uv, err := strconv.ParseUint(s, 10, 64); err == nil {
			f.SetUint(uv)
		}
	case reflect.Float32, reflect.Float64:
		if fv64, err := strconv.ParseFloat(s, 64); err == nil {
			f.SetFloat(fv64)
		}
	case reflect.Bool:
		if bv, ok := parseBoolFlexible(s); ok {
			f.SetBool(bv)
		}
	case reflect.Struct:
		// 结构体递归由上层进行
	default:
		// 不支持的类型，忽略
	}
}

// fillDefaultsRecursive 递归应用默认值（使用缓存），支持嵌套结构体与结构体指针
func fillDefaultsRecursive(v reflect.Value) {
	if v.Kind() != reflect.Struct {
		return
	}

	typ := v.Type()
	// 使用缓存获取 default 标签字段
	defaultFields := getTypeCacheOrStore(typ, v, "default")
	for _, info := range defaultFields {
		fieldVal := v.FieldByIndex(info.fieldIndex)
		defStr := info.fieldName
		if defStr == "" {
			continue
		}
		setDefaultFromStringIfZero(fieldVal, defStr)
	}

	// 处理嵌套结构体与指针结构体
	for i := 0; i < v.NumField(); i++ {
		fieldVal := v.Field(i)
		if !fieldVal.CanSet() {
			continue
		}
		fieldType := v.Type().Field(i).Type
		switch fieldVal.Kind() {
		case reflect.Struct:
			fillDefaultsRecursive(fieldVal)
		case reflect.Pointer:
			if fieldType.Elem().Kind() == reflect.Struct {
				if fieldVal.IsNil() {
					dummy := reflect.New(fieldType.Elem()).Elem()
					nestedDefaults := getTypeCacheOrStore(fieldType.Elem(), dummy, "default")
					if len(nestedDefaults) > 0 {
						fieldVal.Set(reflect.New(fieldType.Elem()))
						fillDefaultsRecursive(fieldVal.Elem())
					}
				} else {
					fillDefaultsRecursive(fieldVal.Elem())
				}
			}
		}
	}
}
