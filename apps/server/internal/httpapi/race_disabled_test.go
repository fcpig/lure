//go:build !race

package httpapi

// raceEnabled 标记当前测试二进制未启用 -race，容量类用例正常执行。
const raceEnabled = false
