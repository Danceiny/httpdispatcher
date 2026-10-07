package apimeta

import (
	"reflect"
	"strings"

	"github.com/spf13/cast"
)

// MethodMeta method的元数据结构
type MethodMeta struct {
	AuthMethod  string            `json:"authMethod"`
	Permissions []string          `json:"permissions"` // 所需权限
	Validations map[string]string `json:"validations"` // 字段校验规则
	Path        string            `json:"path"`
	Tags        []string          `json:"tags"` // API标签
	APIDoc      string            `json:"apidoc,omitempty"`

	Method      reflect.Method `json:"-"` // 忽略序列化
	MethodValue reflect.Value  `json:"-"` // 忽略序列化
	InputType   reflect.Type   `json:"-"` // 忽略序列化
	OutputType  reflect.Type   `json:"-"` // 忽略序列化
	CacheConfig APICacheConfig `json:"cacheConfig"`
	// SuppressHBLog prevents request/response trace persistence for endpoints
	// that intentionally handle transient secret-bearing drafts.
	SuppressHBLog bool `json:"suppressHBLog"`
	// 固有信息
	ServiceName string `json:"serviceName"`
	MethodName  string `json:"methodName"`
	// 操作类型（read/write），用于缓存失效
	OperationType string `json:"operationType"`
	// 参数名列表（从@param注释中解析）
	ParamNames []string `json:"paramNames"`
}

func ParseMethodComment(comments []string) *MethodMeta {
	meta := &MethodMeta{
		Validations: make(map[string]string),
		AuthMethod:  "jwt", // default
		CacheConfig: APICacheConfig{
			Disabled:  false, // 默认启用缓存
			TTL:       300,   // 默认5分钟
			UserLevel: false, // 默认租户级缓存
		},
	}

	// 临时调试（已禁用）
	//fmt.Printf("[DEBUG ParseMethodComment] comments=%v\n", comments)

	for _, c := range comments {
		// 移除注释前缀 // 或 /*
		text := strings.TrimSpace(c)
		text = strings.TrimPrefix(text, "//")
		text = strings.TrimPrefix(text, "/*")
		text = strings.TrimSuffix(text, "*/")
		text = strings.TrimSpace(text)

		// 检查是否包含@param（可能在一行中有多个@param）
		if strings.Contains(text, "@param") {
			// 分割出所有@param
			parts := strings.Split(text, "@param")
			for _, part := range parts[1:] { // 跳过第一个（@param之前的内容）
				part = strings.TrimSpace(part)
				fields := strings.Fields(part)
				if len(fields) >= 1 {
					paramName := fields[0]
					//fmt.Printf("[DEBUG ParseMethodComment] Found param: %s\n", paramName)
					meta.ParamNames = append(meta.ParamNames, paramName)
				}
			}
			continue
		}

		switch {
		case strings.HasPrefix(text, "@jwt"):
			meta.AuthMethod = "jwt"
		case strings.HasPrefix(text, "@permission:"):
			permissionsPart := strings.TrimSpace(strings.TrimPrefix(text, "@permission:"))
			if permissionsPart != "" {
				permissions := strings.Split(permissionsPart, ",")
				for i := range permissions {
					permissions[i] = strings.TrimSpace(permissions[i])
				}
				meta.Permissions = permissions
			}
		case strings.HasPrefix(text, "@tags:"):
			tagsPart := strings.TrimSpace(strings.TrimPrefix(text, "@tags:"))
			if tagsPart != "" {
				tags := strings.Split(tagsPart, ",")
				for i := range tags {
					tags[i] = strings.TrimSpace(tags[i])
				}
				meta.Tags = tags
			}
		case strings.HasPrefix(text, "@apidoc:"):
			meta.APIDoc = strings.Trim(strings.TrimSpace(strings.TrimPrefix(text, "@apidoc:")), `"`)
		case strings.HasPrefix(text, "@auth"):
			tag := strings.TrimSpace(strings.TrimPrefix(text, "@auth:"))
			if !cast.ToBool(tag) && tag != "required" {
				meta.AuthMethod = ""
			}
		case strings.HasPrefix(text, "@validate"):
			parts := strings.SplitN(text, " ", 3)
			if len(parts) == 3 {
				meta.Validations[parts[1]] = parts[2]
			}
		case strings.HasPrefix(text, "@path"):
			path := strings.TrimSpace(strings.TrimPrefix(text, "@path:"))
			// 包含 { 和 } 的路径参数原样接受：不记录警告，也不阻止解析，以便逐步迁移
			// TODO: 在下一个版本中完全禁用路径参数
			meta.Path = path
		case strings.HasPrefix(text, "@cache"):
			parseCacheAnnotation(text, &meta.CacheConfig)
		case strings.HasPrefix(text, "@hblog:"):
			meta.SuppressHBLog = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(text, "@hblog:")), "disabled")
		case strings.HasPrefix(text, "@operation:"):
			parseOperationAnnotation(text, meta)
		}
	}

	return meta
}

// ConfigureCacheForMethod 为方法配置完整的缓存策略
// 包括注解解析和写操作自动检测
func ConfigureCacheForMethod(meta *MethodMeta, comments []string) {
	// 1. 首先检查是否有显式的缓存注解
	hasExplicitCacheAnnotation := false
	for _, c := range comments {
		text := strings.TrimSpace(c)
		text = strings.TrimPrefix(text, "//")
		text = strings.TrimPrefix(text, "/*")
		text = strings.TrimSuffix(text, "*/")
		text = strings.TrimSpace(text)
		if strings.HasPrefix(text, "@cache") {
			hasExplicitCacheAnnotation = true
			break
		}
	}

	// 2. 如果是写操作且没有显式缓存注解，则自动禁用缓存
	if meta.MethodName != "" && IsWriteOperation(meta.MethodName) && !hasExplicitCacheAnnotation {
		meta.CacheConfig.Disabled = true
		// 可以在这里添加日志，但需要导入log包
		// log.Debug("Auto-disabled cache for write operation: %s.%s", meta.ServiceName, meta.MethodName)
	}
}

// parseOperationAnnotation 解析操作类型注解
// 支持的注解格式：
// @operation:read - 读操作
// @operation:write - 写操作
func parseOperationAnnotation(annotation string, meta *MethodMeta) {
	opType := strings.TrimSpace(strings.TrimPrefix(annotation, "@operation:"))
	if opType == "read" || opType == "write" {
		meta.OperationType = opType
	}
}

// parseCacheAnnotation 解析缓存注解
// 支持的注解格式：
// @cache:disabled - 禁用缓存
// @cache:ttl=300 - 设置TTL为300秒
// @cache:userLevel - 启用用户级缓存
// @cache:disabled,ttl=60,userLevel - 组合配置
func parseCacheAnnotation(annotation string, config *APICacheConfig) {
	// 移除 @cache: 前缀
	configStr := strings.TrimSpace(strings.TrimPrefix(annotation, "@cache:"))
	if configStr == "" {
		return
	}

	// 分割配置项
	parts := strings.Split(configStr, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		switch {
		case part == "disabled":
			config.Disabled = true
		case part == "userLevel":
			config.UserLevel = true
		case strings.HasPrefix(part, "ttl="):
			ttlStr := strings.TrimPrefix(part, "ttl=")
			if ttl := cast.ToInt(ttlStr); ttl > 0 {
				config.TTL = ttl
			}
		}
	}
}
