//go:build race

package httpapi

// raceEnabled 标记当前测试二进制启用了 -race。
// bcrypt 等 CPU 密集路径在 race 插桩下会慢约 8 倍，
// 个别容量类用例需要据此跳过，避免撞上 30 秒请求超时中间件。
const raceEnabled = true
