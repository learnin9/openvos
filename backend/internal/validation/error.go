package validation

// Error 只承载可以直接展示给管理员的输入错误。
type Error string

func (e Error) Error() string { return string(e) }
