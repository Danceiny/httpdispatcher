# 注解驱动的缓存配置

## 概述

通过将缓存配置移动到 `apimeta/api_config.go` 中，我们实现了注解驱动的自动缓存配置。开发者可以直接在方法注释中使用 `@cache` 注解来配置缓存策略，无需手动维护配置文件。

## 配置结构

### APICacheConfig
```go
type APICacheConfig struct {
    // 是否禁用缓存
    Disabled bool `json:"disabled"`
    // TTL（秒）
    TTL int `json:"ttl"`
    // 是否需要用户级隔离
    UserLevel bool `json:"userLevel"`
}
```

### GlobalCacheConfig
```go
type GlobalCacheConfig struct {
    // 全局缓存开关
    Disabled bool `json:"disabled"`
    // 默认TTL（秒）
    DefaultTTL int `json:"defaultTTL"`
    // API级别的缓存策略
    APIStrategies map[string]APICacheConfig `json:"apiStrategies"`
}
```

## 注解语法

### 基础语法
```go
// @cache:option1,option2,option3
```

### 支持的选项

1. **disabled** - 禁用缓存
   ```go
   // @cache:disabled
   ```

2. **ttl=<seconds>** - 设置TTL（秒）
   ```go
   // @cache:ttl=300    // 5分钟
   // @cache:ttl=1800   // 30分钟
   ```

3. **userLevel** - 启用用户级缓存隔离
   ```go
   // @cache:userLevel
   ```

### 组合配置
```go
// @cache:ttl=600,userLevel           // TTL=10分钟，用户级缓存
// @cache:disabled,ttl=60,userLevel   // 禁用缓存（其他选项被忽略）
```

## 使用示例

### 搜索服务
```go
type SearchService struct{}

func (s *SearchService) Name() string {
    return "search"
}

// HotelRates 查询酒店价格
// @cache:ttl=60 - 缓存1分钟，适合价格数据的短期缓存
func (s *SearchService) HotelRates(ctx context.Context, req HotelRatesRequest) (*protocol.Response[HotelRatesResponse], error) {
    // 业务逻辑
}

// CheckAvail 检查可用性
// @cache:ttl=30 - 缓存30秒，实时性要求更高
func (s *SearchService) CheckAvail(ctx context.Context, req HotelRatesRequest) (*protocol.Response[bool], error) {
    // 业务逻辑
}
```

### 用户服务
```go
type UserService struct{}

func (u *UserService) Name() string {
    return "user"
}

// GetProfile 获取用户资料
// @cache:ttl=600,userLevel - 缓存10分钟，用户级隔离
func (u *UserService) GetProfile(ctx context.Context, req UserProfileRequest) (*protocol.Response[UserProfileResponse], error) {
    // 业务逻辑
}

// GetPreference 获取用户偏好
// @cache:ttl=1200,userLevel - 缓存20分钟，用户级隔离
func (u *UserService) GetPreference(ctx context.Context, req UserProfileRequest) (*protocol.Response[map[string]interface{}], error) {
    // 业务逻辑
}
```

### 内容服务
```go
type ContentService struct{}

func (c *ContentService) Name() string {
    return "content"
}

// HotelStaticDetail 获取酒店静态详情
// @cache:ttl=1800 - 缓存30分钟，静态内容可以缓存较长时间
func (c *ContentService) HotelStaticDetail(ctx context.Context, req HotelDetailRequest) (*protocol.Response[HotelDetailResponse], error) {
    // 业务逻辑
}
```

### 订单服务
```go
type OrderService struct{}

func (o *OrderService) Name() string {
    return "order"
}

// GetRealTimeStatus 获取实时订单状态
// @cache:disabled - 禁用缓存，实时数据不应缓存
func (o *OrderService) GetRealTimeStatus(ctx context.Context, req OrderStatusRequest) (*protocol.Response[OrderStatusResponse], error) {
    // 业务逻辑
}
```

## 缓存策略建议

### 按数据类型分类

| 数据类型 | 建议注解 | 说明 |
|---------|---------|------|
| 静态内容 | `@cache:ttl=1800` | 30分钟-1小时，内容变化频率低 |
| 价格数据 | `@cache:ttl=60` | 30秒-2分钟，需要相对实时 |
| 用户配置 | `@cache:ttl=600,userLevel` | 10-20分钟，用户级隔离 |
| 搜索结果 | `@cache:ttl=300` | 1-5分钟，平衡性能和实时性 |
| 实时状态 | `@cache:disabled` | 禁用缓存，确保数据实时性 |

### 按缓存级别分类

- **租户级缓存**：公共数据、搜索结果、静态内容
  ```go
  // @cache:ttl=300
  ```

- **用户级缓存**：个人资料、用户偏好、个人仪表板
  ```go
  // @cache:ttl=600,userLevel
  ```

- **禁用缓存**：敏感数据、实时状态、频繁变化的数据
  ```go
  // @cache:disabled
  ```

## 默认配置

没有 `@cache` 注解时看方法名：
- `Get`、`List`、`Query`、`Search`、`Find`、`Count` 开头的是读操作：缓存 `300` 秒（5 分钟），同一租户、同一客户的人共用一份（`UserLevel` 为 `false`）。答案因人而异的接口（我的消息、我的积分、未读数）要写 `@cache:userLevel` 或 `@cache:disabled`，否则同事会看到彼此的答案。
- 其余一律当作写操作：不缓存，执行后清掉调用方租户读过的缓存。名字不常见的读操作写一行 `// @operation: read`，就和上一条一样。

## 向后兼容性

- 保持了与现有 `httpdispatcher.CacheConfig` 的兼容性
- 现有的配置文件方式仍然有效
- 注解配置优先级高于全局配置

## 优势

1. **声明式配置**：缓存策略直接在方法旁边声明，提高可读性
2. **类型安全**：编译时检查，减少配置错误
3. **自动化**：无需手动维护配置文件
4. **灵活性**：支持方法级别的精细化配置
5. **可维护性**：配置与代码同步，减少维护成本

## 注意事项

1. **注解格式**：必须严格按照 `@cache:option1,option2` 格式
2. **TTL值**：必须是正整数，0或负数将被忽略
3. **空格处理**：注解解析器会自动处理空格
4. **优先级**：注解配置优先于全局配置
5. **测试覆盖**：建议为使用缓存注解的方法编写相应的测试
