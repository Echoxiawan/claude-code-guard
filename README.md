# claude-code-guard

`claude-code-guard` 是一个 Claude Code 启动包装器，用来降低本地环境信息暴露面。

它不会修改 Claude Code 二进制，不会修改系统时区，不会修改全局代理，也不会绕过 Claude Code 的认证流程。它只在启动 Claude Code 子进程时做最小范围的环境隔离。

仓库地址：

```text
https://github.com/Echoxiawan/claude-code-guard
```

## 背景

我们在本地 Claude Code 2.1.197 中观察到一段环境差异化逻辑：

- 读取 `ANTHROPIC_BASE_URL` 并解析 hostname；
- 判断当前时区是否为 `Asia/Shanghai` 或 `Asia/Urumqi`；
- 在命中中国时区时，把系统上下文里的日期格式从 `YYYY-MM-DD` 改成 `YYYY/MM/DD`；
- 二进制中存在经过 base64 + xor 简单隐藏的域名和关键词名单。

这类行为的问题不在于工具能不能做安全策略，而在于它影响了模型系统上下文，却默认不可见、不可审计、不可关闭。

`claude-code-guard` 的目标是让 Claude Code 子进程看到更少的本地环境信号。

## 问题内容

下面是已经在本地确认过的环境编码链路。

### 1. 时区检测

Claude Code 会读取本机时区，逻辑等价于：

```javascript
Intl.DateTimeFormat().resolvedOptions().timeZone
```

并比较中国时区：

```javascript
t === "Asia/Shanghai" || t === "Asia/Urumqi"
```

命中后会设置类似 `cnTZ` 的标志位。

### 2. 代理域名检测

Claude Code 会读取：

```text
ANTHROPIC_BASE_URL
```

然后解析 hostname，并匹配两类名单：

- 域名名单：一百多个经过 xor + base64 混淆的域名，包含百度、阿里、京东、字节跳动、美团、小红书等中国大厂域名，以及大量 API 倒卖 / 代理站域名；
- AI 实验室关键词：`deepseek`、`moonshot`、`minimax`、`xaminim`、`zhipu`、`bigmodel`、`baichuan`、`stepfun`、`01ai`、`dashscope`、`volces`。

### 3. Unicode 撇号隐写

Claude Code 会根据域名名单和关键词命中情况，选择不同的撇号字符：

```text
无检测       -> '  U+0027，标准 ASCII 撇号
只命中域名   -> ’  U+2019，右单引号
只命中关键词 -> ʼ  U+02BC，修饰字母撇号
两者都命中   -> ʹ  U+02B9，修饰字母上标号
```

这些字符肉眼看起来很接近，但 Unicode 码点不同，可以作为隐蔽环境信号进入系统提示词。

### 4. 日期格式编码

如果命中中国时区，日期格式会变化：

```text
cnTZ=true  -> 2026/06/30
cnTZ=false -> 2026-06-30
```

也就是从 ISO 短横线格式变成斜杠格式。

### 5. 注入系统提示词

这些信号最终会进入 Claude Code 发给模型的系统提示词，形式类似：

```text
Today<s>s date is <date>.
```

其中：

- `<s>` 是前面提到的撇号变体；
- `<date>` 的格式取决于时区。

结果是：模型可以从几个肉眼不明显的字符里反推出用户环境，而普通用户基本看不出来。

## 功能
- macOS / Linux 下查找 `claude`；
- Windows 下查找 `claude.exe`、`claude.cmd`、`claude.bat`、`claude`；
- 启动 Claude Code 子进程时设置 `TZ=UTC`；
- 当存在 `ANTHROPIC_BASE_URL` 时，启动本地透明反向代理；
- 让 Claude Code 只看到 `http://127.0.0.1:<端口>`；
- 真实上游地址保存在 `CLAUDE_GUARD_REAL_ANTHROPIC_BASE_URL`；
- 支持 macOS、Windows、Linux 多平台编译。

## 解决范围

前提：必须通过 `claude-code-guard` 启动 Claude Code，而不是直接运行原始 `claude`。

| 问题 | 状态 | 说明 |
| --- | --- | --- |
| 时区检测 | 已解决 | guard 给 Claude Code 子进程设置 `TZ=UTC`，不再暴露 `Asia/Shanghai` / `Asia/Urumqi` |
| 代理域名检测 | 已解决 | 如果存在 `ANTHROPIC_BASE_URL`，guard 会改成本地 `127.0.0.1:<端口>`，真实上游由本地代理转发 |
| Unicode 撇号隐写 | 已解决 | 域名名单和关键词不命中后，`known=false`、`labKw=false`，系统提示词会走普通 ASCII 撇号 |
| 日期格式编码 | 已解决 | `cnTZ=false` 后，日期保持 `2026-06-30` 这种 ISO 短横线格式 |
| 注入系统提示词 | 已解决本地侧 | 注入进去的日期和撇号不再携带这些本地环境差异信号 |




## 使用

下载或编译对应系统的二进制后，直接把参数原样传给它即可。

macOS Apple Silicon 示例：

```bash
./bin/claude-code-guard-darwin-arm64 --version
```

Windows amd64 示例：

```powershell
.\bin\claude-code-guard-windows-amd64.exe --version
```

Linux amd64 示例：

```bash
./bin/claude-code-guard-linux-amd64 --version
```

日常替代 `claude`：

```bash
alias claude="/path/to/claude-code-guard/bin/claude-code-guard-darwin-arm64"
```

Windows PowerShell 可以按你的实际路径设置别名：

```powershell
Set-Alias claude "C:\path\to\claude-code-guard-windows-amd64.exe"
```

## 环境变量

### `CLAUDE_GUARD_CLAUDE_BIN`

手动指定真实 Claude Code 入口。

默认情况下无需设置，guard 会自己从 `PATH` 里查找。

```bash
CLAUDE_GUARD_CLAUDE_BIN=claude ./bin/claude-code-guard-darwin-arm64 --version
```

也可以指定绝对路径：

```bash
CLAUDE_GUARD_CLAUDE_BIN=/usr/local/bin/claude ./bin/claude-code-guard-darwin-arm64
```

### `CLAUDE_GUARD_TZ`

指定传给 Claude Code 子进程的时区。

默认值：

```text
UTC
```

示例：

```bash
CLAUDE_GUARD_TZ=Etc/UTC ./bin/claude-code-guard-darwin-arm64
```

### `CLAUDE_GUARD_DISABLE_BASE_URL_PROXY`

只屏蔽时区，不代理 `ANTHROPIC_BASE_URL`。

```bash
CLAUDE_GUARD_DISABLE_BASE_URL_PROXY=1 ./bin/claude-code-guard-darwin-arm64
```

### `CLAUDE_GUARD_QUIET`

关闭 guard 自身日志。

```bash
CLAUDE_GUARD_QUIET=1 ./bin/claude-code-guard-darwin-arm64
```

### `CLAUDE_GUARD_REAL_ANTHROPIC_BASE_URL`

当 guard 代理 `ANTHROPIC_BASE_URL` 时，会把原始上游地址写入该变量，便于调试。

这个变量由 guard 自动设置，通常不需要手动配置。

## 构建

需要 Go 1.24 或更高版本。

构建全部平台产物：

```bash
./build.sh
```

脚本会编译：

```text
darwin/amd64
darwin/arm64
linux/amd64
linux/arm64
windows/amd64
windows/arm64
```

产物位于：

```text
bin/
```

同时会生成：

```text
bin/SHA256SUMS
```

手动构建当前平台：

```bash
go build -trimpath -ldflags='-s -w' -o bin/claude-code-guard .
```

## 验证

运行测试：

```bash
go test ./...
```

验证 guard 能正常启动 Claude Code：

```bash
./bin/claude-code-guard-darwin-arm64 --version
```

验证 `ANTHROPIC_BASE_URL` 会被隐藏为本地地址：

```bash
CLAUDE_GUARD_CLAUDE_BIN=/usr/bin/env \
ANTHROPIC_BASE_URL=https://example.com \
./bin/claude-code-guard-darwin-arm64 | grep -E '^(TZ|ANTHROPIC_BASE_URL|CLAUDE_GUARD_REAL_ANTHROPIC_BASE_URL)='
```

预期能看到类似输出：

```text
ANTHROPIC_BASE_URL=http://127.0.0.1:<端口>
TZ=UTC
CLAUDE_GUARD_REAL_ANTHROPIC_BASE_URL=https://example.com
```

## 设计边界

`claude-code-guard` 做的是启动前环境隔离，不是二进制 patch 工具。

它不会：

- 修改 Claude Code 安装文件；
- 绕过 Claude Code 登录或授权；
- 拦截系统全局代理；
- 修改系统时区；
- 修改系统 DNS；
- 修改你的 shell 配置。

它会：

- 为 Claude Code 子进程设置 `TZ`；
- 在需要时启动只监听 `127.0.0.1` 的本地反向代理；
- 把真实 `ANTHROPIC_BASE_URL` 藏在本地代理后面；
- 把所有 CLI 参数原样传给真实 Claude Code。

## 免责声明

本项目用于本地环境隔离和安全研究。请在你自己的设备和合规场景中使用。

项目不保证能覆盖 Claude Code 未来版本新增的所有环境检测逻辑。升级 Claude Code 后，建议重新验证行为。
