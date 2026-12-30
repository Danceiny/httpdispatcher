package tokenstore

import "errors"

var (
	// ErrNotFound 表示 token 不存在
	ErrNotFound = errors.New("token not found")
	// ErrExpired 表示 token 已过期
	ErrExpired = errors.New("token expired")
	// ErrUnavailable 表示存储不可用（例如Redis不可用）
	ErrUnavailable = errors.New("token store unavailable")
)

// IsNotFound 判断是否为数据不存在错误
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// IsExpired 判断是否为 token 过期错误
func IsExpired(err error) bool {
	return errors.Is(err, ErrExpired)
}

// IsMissing 判断是否为 token 不存在或过期错误
func IsMissing(err error) bool {
	return IsNotFound(err) || IsExpired(err)
}

// IsUnavailable 判断是否为存储不可用错误
func IsUnavailable(err error) bool {
	return errors.Is(err, ErrUnavailable)
}
