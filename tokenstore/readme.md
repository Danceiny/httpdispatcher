# staging/httpdispatcher/tokenstore

> 当前性说明：本文描述当前目录职责和常用入口；变化时必须同步更新。

## 职责

Token 存储，提供 Token 的统一存储抽象，支持 Redis、内存及故障转移。

## 当前边界

- **属于本目录**：Token 存储接口定义、Redis 存储、内存存储、故障转移、存储错误定义。
- **不属于本目录**：具体 Token 生成逻辑（由各认证模块负责）、用户会话管理（由 service/session 负责）。

## 常用入口

- `store.go`：Token 存储接口定义与工厂方法。
- `redis.go`：基于 Redis 的 Token 存储实现。
- `memory.go`：基于内存的 Token 存储实现。
- `failover.go`：Token 存储故障转移策略。
- `errors.go`：Token 存储相关错误定义。
- `logging.go`：`Logger`（`Infoc`/`Warnc` 两个函数值，默认 log/slog）；宿主在启动时 `SetLogger` 装入，函数不要再包一层（调用方归属按栈深取）。
- `redis.go` 的 `Client`：`RedisStore` 只用到的四个调用（`GetCtx`/`SetexCtx`/`DelCtx`/`EvalCtx`），go-zero 的 `*redis.Redis` 原样满足。

## 验证方式

```bash
python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./tokenstore/...
```

本目录是独立 Go 模块 `github.com/Danceiny/httpdispatcher` 的一部分，不得导入 `hotel/...`；详见 `staging/httpdispatcher/AGENTS.md`。
