# 代码审查 — feat/ai-assistant

审查对象：`origin/main...feat/ai-assistant`（HEAD `2f01a26`），38 个文件、+5119/−6。

说明：本仓库没有 `.planning/`，也没有 GSD 的 `workflows/code-review.md`，因此按"审查一个 feature 分支"的方式直接做深度审查，产物落在此文件。所有结论都来自逐行读代码；其中 H1 有可复现实验（临时测试写完后已删除，未入库），H2 由 x/crypto/ssh 源码证实，M10 由 `-race` 输出证实，其余为代码路径核对。

## 高

### H1. `idleGuard` 是"整轮总时长上限"，不是"空闲超时"（已复现）

`internal/ai/health.go:60-77` 的 `idleGuard` 只做一次 `time.AfterFunc(d, cancel)`，之后从不 `Reset`。因此它不是"90 秒没有数据就停"，而是"这一轮从开始算 90 秒就停"。

复现：guard 设 100ms、每 30ms 推一个 beat，第三次 beat 后仍被取消 —— `guard fired after 3 beats in 600ms: context canceled`。也就是说，一个认真作答的长回复（或长时间输出 reasoning 的模型）会在 90 秒处被拦腰切断，并报"the provider went quiet for 1m30s"，用户看到的是"服务端不说话"而不是"我们把它停了"。

修法：换成可重置的定时器，在 stream 循环里每个事件 poke 一次。

```go
type idleWatch struct {
	mu sync.Mutex
	t  *time.Timer
}

func (w *idleWatch) poke() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.t == nil {
		w.t = time.AfterFunc(streamIdle, cancel)
		return
	}
	w.t.Reset(streamIdle)
}
```

### H2. SSH 命令的 stderr 被丢弃

`internal/ai/runner.go:50` 写了 `sess.Stderr = nil`，注释却是"stderr joins stdout"。x/crypto/ssh 的 `ssh/session.go:519-525` 里 `stderr()` 明确：`if s.Stderr == nil { s.Stderr = io.Discard }`。

后果：`ls /nope` 这类"退出码非 0、错误只写在 stderr"的命令，agent 拿到空输出，会以为执行成功并继续往下推理。

修法：`sess.Stderr` 指向一个加锁 buffer，`sess.Wait()` 之后把内容并进输出（并标注来源）。

### H3. 流中途被掐断时，用户看到裸 `context canceled`

`internal/ai/agent.go:190-222`：循环里 `if ev.Err != nil { ...; return b.String(), ev.Err }` 先返回，于是 `live.Err() != nil && health.Bytes == 0 → errStreamIdle` 这条专门为此写的本地化分支永远走不到。

结果：正是"中途卡住"这种最该给出人话的场景，用户看到的是 `context canceled`。修法：把"context 已取消但一个字节都没收到"的判定提到返回之前。

## 中

### M1. Stop 之后可能残留一条幽灵确认条

`internal/app/aipanel.go:417-448` 的 `aiAskConfirm` 通过 `plat.Post` 把 `q.asking` / `q.answering` 摆上去；`stopAI`（`aipanel.go:179-199`）只清当时的值。若 posted 闭包在取消之后才执行，就会重新种下状态 —— 界面留着一条"要点确认"的横幅，点 Run 什么也不会发生。修法：posted 闭包里先判 `ctx.Err()`。

### M2. 三个 client 的生产者 goroutine 在发送上不监听 ctx

`internal/ai/client_openai.go:78-96` / `client_anthropic.go:78-100` / `client_google.go:78-113`：`events <- StreamEvent{...}` 是无 select 的裸发送。消费者提前退出（用户点 Stop、或 agent 出错返回）时生产者永久阻塞在发送上，`defer close(events)` 不执行，HTTP body 与 `AfterFunc` 一起挂着。修法：每个发送点包 `select { case <-ctx.Done(): ... return; case events <- ev: }`。

### M3. `dump.log` 无上限

`internal/app/aipanel.go:1026-1043`：每次卡死追加一份约 1MB 的全 `Stack`，`O_APPEND` 无轮转。反复卡死会把磁盘堆满。修法：写前判断大小，超过阈值（例如 5MB）就轮转一份 `.old`。

### M4. 安全规则漏掉 GNU 长选项

`internal/ai/safety.go:33` 的正则 `\brm\s+(-[a-z-]*\s+)*-[a-z]*[rf]` 只认 `-r` / `-rf` 这类短选项，`rm --recursive --force` 不匹配 → 在 auto 模式下被判成 safe、不经确认直接执行。修法：补长选项分支，或者干脆按"命令名 + 是否带危险参数"解析 argv。

### M5. `modelsFrom` 只写不读

`internal/app/aipanel.go:76,990`：字段记录了"这批模型是哪个 provider 拉的"，但没有任何地方读它。先对 A 拉模型、随后切到 B，晚到的响应会把 A 的模型塞进 B 的 combobox。修法：渲染时校验 `modelsFrom == q.settings.Provider`，或直接删掉这个字段。

### M6. Google 的 `/v1` 回退对 Gemini 不成立

`internal/ai/models.go:56-57`：所有协议共用 `basesFor` 的 `[base, base+/v1]` 回退，但 Gemini 的列表接口在 `/v1beta`。真 Gemini 端点或自建网关走这条路会两次都 404。修法：按协议给回退路径，或 Gemini 直接不给回退。

### M7. 单条工具输出会原样进历史

`internal/ai/runner.go:32-87`：显示层按 `OutputLimit`（1MB）截断，但进入 `Session.Messages` 的是完整输出。一次 `cat` 大文件就能让下一次请求带着几 MB 文本，轻则慢、重则被 provider 以 413 拒绝。修法：入历史前再截一刀（例如 256KB），并注明"输出已截断"。

```go
const historyOutputLimit = 256 << 10

func clipForHistory(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…(output truncated)"
}
```

### M8. `WatchMainThread` 每轮超时堆两个 goroutine

`internal/app/aipanel.go:1070-1108`：每轮超时都 `go func(){ <-ran }()`。`close(ran)` 不会阻塞，主线程真的回不来的话这些 waiter 永不退出，卡几次就堆几个。这两个 waiter 可以整段删掉。

### M9. key 字段会保存两次

`internal/app/aipanel.go:941-946`：`in.OnSubmit(save)` 与 `if in.Submitted() { save() }` 同时命中。功能无害，但和页面里其他输入框的写法不一致，容易让人误以为有两套提交路径。

### M10. `ag.last` 存在 data race（`-race` 已抓到）

`internal/ai/agent.go:219` 写、`internal/ai/health.go:50`（`Health()`）读，两边无同步。跑 `-race` 直接报 write/read 冲突。修法：`last` 加 mutex，或约定只在 `Run` 返回后同 goroutine 读。

### M11. 死代码：`a.plat.Post(func(){})`

`internal/app/aipanel.go:152`，一个什么都不做的 Post。删掉即可。

## 低

- `internal/ai/provider.go` 的 `SupportsReasoning` 全仓无人读，catalog 里标了也没用。
- `internal/ai/prompt.go` 的 `BuildTaskPrompt` / `BuildSystemMessageFromProvider` / `FetchConnectedHosts` 全仓无引用，且 `BuildTaskPrompt` 里硬编码了 `Model: gpt-4o-mini` 和占位文案 —— 实验残留，建议清掉，别等它以后被误接上。
- `internal/ai/agent.go:201,205` 对同一个 reasoning 事件 `beats.Add(1)` 两次，只影响 stall 的统计口径。

## 测试与噪声

`internal/ai` 有 33 个测试（client 12 / agent 7 / safety 6 / store 2 / types 4 / models 2），`internal/app/aipanel_test.go` 有 10 个，覆盖了 key 字段输入、拉模型成功/失败、DNS 错误本地化、delta 合并（1000 个 delta 只产生 1 个 post）、空回复、思考行、dump 落盘、确认框不阻塞与超时放弃 —— 这几条正是历史上的坑，值得保留。

`internal/app` 全量跑有 4 个 flake（`TestSysInfoPopover`、`TestSysInfoStaleReads`、`TestEditorChangesEveryField`、`TestCommandBarServerHistoryNotTurnedOff`），在 `origin/main` 基线上同样失败，属于测试环境（无桌面/无会话）问题，与本次改动无关。

顺带确认了同步边界：`internal/config/sync.go` 的 `syncedSettings` 含 `aiProvider/aiModel/aiPermission/aiMaxTokens`，`localSettings` 含 `aiBaseURL`（本机自己的端点，不该跨机同步），key 走凭据库不进 settings —— 这个划分是对的。

## 建议顺序

1. H1（整轮被切断，影响每一次长回答）
2. H2（看不见错误，会带偏后续推理）
3. H3（最该说人话的地方说了 `context canceled`）
4. M3（dump.log 撑爆磁盘）
5. M2 / M8（goroutine 泄漏，卡多次才显形）
6. M7（请求体积失控）
7. M4（auto 模式下漏确认）
8. 其余（M1/M5/M6/M9/M10/M11 与低优先项，可一并收）

---

## 修复状态（0.7.6）

已修：H1（`idleGuard` 改为可 `Reset`，每个 delta 都推后截止时间，新增 `TestIdleGuardReset`）、H2（stderr 用带锁 buffer 收集，`Wait` 后并入输出并标 `[stderr]`）、H3（`ev.Err` 且零字节时先判 `live.Err()`，返回 `errStreamIdle` 而不是裸 `context canceled`）、M2（三个 client 的发送改为 `send(ctx,…)` 的 `select`，消费者退出时生产者随之返回）、M3（`dump.log` 超 8MB 轮转一份 `.old`）、M4（rm 规则同时认 `-rf/-fr` 与 `--recursive/--force/--no-preserve-root`）、M5（渲染时校验 `modelsFrom`，换 provider 后不显示上一家的列表）、M6（Google 列表走 `/v1beta/models`，base 已带版本时不再重复）、M7（入历史的工具输出按 256KB 截断并注明，新增 `TestClipForHistory`）、M8（探针 goroutine 用 round context 退出，`TestWatchMainThreadDoesNotLeak` 通过）、M9（key 字段只留 `OnSubmit` 一条提交路径）、M10（`ag.last` 由 `lastMu` 保护，`-race` 通过）、M11（删掉空的 `plat.Post`）、低优先项（无引用的 `internal/ai/prompt.go` 整文件删除）。

另：新增 AI 会话管理（多会话列表、切换、新建、重命名、删除二次确认、离场即存、空会话不落盘），并把 `Store.Load` 移到 goroutine，加载期间用户已经开始的会话不会被读盘结果顶掉。
