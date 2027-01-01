package app

// 统一工作台会话代码块：对齐 Orca NativeChatCodeBlock（src/renderer/src/components/
// native-chat/markdown/code/NativeChatCodeBlock.tsx 与 assets/main.css）。
//
//   - 容器：圆角 10px（Orca rounded-lg = --radius = 0.625rem），1px 前景 7% 边框，
//     底色浅色 = 画布混 2% 前景（--chat-code-surface 的 light 分支，不透明），
//     深色 = 前景 3.5% 透明叠层（dark 分支，--chat-code-base: transparent）；
//   - 有语言：顶部 30px 语言栏（h-7.5 / px-3），左语言名 12px 系统字体、weak 前景色，
//     右侧「自动换行 / 复制代码」常显；代码 12px 等宽、行高 1.625，
//     左右 12px、底 12px（pt-0.5 由 Body 自带 0.25em 近似）；
//   - 无语言：没有标题栏；两个动作按钮覆盖在右上角（top/right 6px），
//     hover / 焦点 / 复制中才显示（Orca can-hover opacity-0 group-hover:opacity-100）；
//     代码区右侧预留 74px（Orca mr-17 = 68px + pr-1.5 = 6px），长行滚动不会钻到按钮下面；
//   - 复制：写入剪贴板后 1.5s 内图标变绿勾、提示「已复制」（Orca NativeChatCopyButton）；
//   - 默认不自动换行（Orca wrapped 默认 false），按钮切换；状态存在本地 ui.Local，不落盘。
//
// 只在 COS 工作台会话注入（a.cosWBMarkdownOptionsFor），不影响 Alma 其它聊天页的 w5CodeBlock。

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBCodeRadius     = 10 // Orca rounded-lg = --radius (0.625rem)
	cosWBCodeBtnRadius  = 8  // Orca rounded-md = --radius * 0.8
	cosWBCodeBtnSize    = 24 // Orca size-6
	cosWBCodeIconSize   = 14 // Orca size-3.5
	cosWBCodeFontSize   = 12 // Orca --text-chat-code: 0.75rem
	cosWBCodeLineHeight = 1.625
	cosWBCodeHeaderH    = 30 // Orca h-7.5
	cosWBCodePadX       = 12 // Orca px-3
	cosWBCodePadY       = 12 // Orca p-3 / pb-3
	cosWBCodeReserveX   = 74 // Orca mr-17 (68px) + pr-1.5 (6px)
	cosWBCodeCopyHold   = 1500 * time.Millisecond
)

// cosWBCodeState 是单个代码块的本地交互状态（不持久化）：是否折行 + 最近一次复制时刻。
type cosWBCodeState struct {
	wrap     bool
	copiedAt time.Time
}

// cosWBCodeBlockFor 返回注入到 COS markdown Options 的代码块渲染器。
// fs 是当前会话正文字号（Body 自带的 0.25em 顶距要用它反推无语言块补多少）。
func (a *App) cosWBCodeBlockFor(fs float32) func(c *ui.Context, b *markdown.CodeBlockView) {
	if fs <= 0 {
		fs = 13
	}
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		a.cosWBCodeBlock(c, b, fs)
	}
}

// cosWBCodePalette 取当前会话调色板：渲染前 applyMarkdownTheme(p) 已记录 a.mdPal；
// 单测/直接调用时退回按 mdDark 选择默认明暗主题。
func (a *App) cosWBCodePalette() *theme.Palette {
	if a != nil {
		if a.mdPal != nil {
			return a.mdPal
		}
		if a.mdDark {
			return paletteDark
		}
	}
	return paletteLight
}

// cosWBCodeSurface 对齐 Orca --chat-code-surface：
// 浅色把 2% 前景混进会话画布（不透明，白画布上约为 #fafafa，叠在用户气泡上也保持画布底）；
// 深色是 3.5% 前景的透明叠层（--chat-code-base: transparent）。
func (a *App) cosWBCodeSurface(p *theme.Palette) ui.Color {
	if p.Dark {
		return p.Foreground.Alpha(0.035)
	}
	return a.w5Page(p).Mix(p.Foreground, 0.02)
}

func (a *App) cosWBCodeBlock(c *ui.Context, b *markdown.CodeBlockView, fs float32) {
	p := a.cosWBCodePalette()
	surface := a.cosWBCodeSurface(p)
	border := p.Foreground.Alpha(0.07)
	col := ui.Column(c).FillWidth().AlignSelf(ui.Stretch).Radius(cosWBCodeRadius).Border(1, border).Background(surface).Clip()
	st := ui.Local(col, "coswb-code-state", func() cosWBCodeState { return cosWBCodeState{} })
	if st == nil {
		st = &cosWBCodeState{}
	}
	b.Wrap = st.wrap
	code := b.Code()
	hasCode := strings.TrimSpace(code) != ""
	hasLang := strings.TrimSpace(b.Language) != ""
	copied := !st.copiedAt.IsZero() && c.Now().Sub(st.copiedAt) < cosWBCodeCopyHold
	hov := col.Hovered()
	col.Children(func() {
		if hasLang {
			ui.Row(c.Key("coswb-code-head")).Height(cosWBCodeHeaderH).
				Padding(0, cosWBCodePadX, 0, cosWBCodePadX).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, cosWBCodeLanguageLabel(b.Language)).FontSize(12).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…").Unselectable()
				if hasCode {
					ui.Row(c.Key("coswb-code-actions")).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
						a.cosWBCodeWrapButton(c, p, st)
						a.cosWBCodeCopyButton(c, p, b, code, st, copied)
					})
				}
			})
		}
		// Body 自己会加 0.25em 顶距（th.CodeBlockPadding 已在 cosWBMarkdownOptionsFor 置 0），
		// 其余边距由这里按 Orca 的 px-3 / pt-0.5 / pb-3 给。
		if hasLang {
			wrap := ui.Column(c).FillWidth().Padding(0, cosWBCodePadX, cosWBCodePadY, cosWBCodePadX)
			wrap.Children(func() {
				b.Body(c).FontSize(cosWBCodeFontSize).LineHeight(cosWBCodeLineHeight)
			})
		} else {
			topPad := cosWBCodePadY - 0.25*fs
			if topPad < 0 {
				topPad = 0
			}
			wrap := ui.Column(c).FillWidth().Padding(topPad, cosWBCodeReserveX, cosWBCodePadY, cosWBCodePadX)
			wrap.Children(func() {
				b.Body(c).FontSize(cosWBCodeFontSize).LineHeight(cosWBCodeLineHeight)
			})
		}
		if hasLang || !hasCode {
			return
		}
		lane := ui.Column(c.Key("coswb-code-lane")).Absolute().Top(0).Bottom(0).Right(0).PassThrough()
		lane.Children(func() {
			row := ui.Row(c.Key("coswb-code-overlay")).Margin(6, 6, 0, 0).Gap(2).AlignItems(ui.Center).PassThrough()
			// 未悬停/未聚焦时按钮上盖一层透明遮挡（等价 Orca 的 pointer-events-none，但按钮仍留在
			// focusOrder/无障碍树里；不能用 IgnoreInput——它会把按钮移出 focusOrder，键盘永远够不到，
			// FocusWithin 也就永远 false）。键盘 Tab 进按钮后 FocusWithin 为真，下一帧显形并可回车触发。
			shown := hov || copied || row.FocusWithin()
			op := float32(0)
			if shown {
				op = 1
			}
			row.Opacity(row.AnimateWith("op", op, 150*time.Millisecond, ui.CubicBezier(.25, .1, .25, 1)))
			row.Children(func() {
				if !shown {
					ui.Box(c.Key("coswb-code-shield")).Absolute().Left(0).Top(0).Right(0).Bottom(0)
				}
				a.cosWBCodeWrapButton(c, p, st)
				a.cosWBCodeCopyButton(c, p, b, code, st, copied)
			})
		})
	})
}

// cosWBCodeWrapButton 对齐 Orca NativeChatCodeWrapButton：24×24、圆角 8、14px 图标；
// 换行开启时保持 accent 底（aria-pressed:bg-accent aria-pressed:text-accent-foreground）。
func (a *App) cosWBCodeWrapButton(c *ui.Context, p *theme.Palette, st *cosWBCodeState) {
	label := "自动换行"
	if st.wrap {
		label = "关闭自动换行"
	}
	fg := p.MutedForeground
	if st.wrap {
		fg = p.Foreground
	}
	g := ghostIcon{
		w: cosWBCodeBtnSize, radius: cosWBCodeBtnRadius, icon: cosWBCodeIconSize,
		fg: fg, hoverFg: p.Foreground, hoverBg: hoverFill(p),
	}
	btn := g.build(c.Key("coswb-code-wrap"), p, artFIWrapText, label)
	if st.wrap {
		btn.Background(hoverFill(p))
	}
	if btn.Clicked() {
		st.wrap = !st.wrap
	}
}

// cosWBCodeCopyButton 对齐 Orca NativeChatCopyButton：复制后 1.5s 内显示绿勾与「已复制」，
// 其它时候是常规「复制代码」图标按钮。
func (a *App) cosWBCodeCopyButton(c *ui.Context, p *theme.Palette, b *markdown.CodeBlockView, code string, st *cosWBCodeState, copied bool) {
	label, icon := "复制代码", luCopy
	fg, hoverFg := p.MutedForeground, p.Foreground
	if copied {
		label, icon = "已复制", luCheck
		fg, hoverFg = cosIndGreen(p), cosIndGreen(p)
	}
	g := ghostIcon{
		w: cosWBCodeBtnSize, radius: cosWBCodeBtnRadius, icon: cosWBCodeIconSize,
		fg: fg, hoverFg: hoverFg, hoverBg: hoverFill(p),
	}
	btn := g.build(c.Key("coswb-code-copy"), p, icon, label)
	if btn.Clicked() {
		c.WriteClipboard(strings.TrimSuffix(code, "\n"))
		st.copiedAt = c.Now()
		c.After(cosWBCodeCopyHold)
	}
}

var cosWBCodeKnownLabels = map[string]string{
	"":           "纯文本",
	"bash":       "Bash",
	"c":          "C",
	"carousel":   "carousel",
	"cpp":        "C++",
	"css":        "CSS",
	"diff":       "Diff",
	"go":         "Go",
	"graphql":    "GraphQL",
	"html":       "HTML",
	"java":       "Java",
	"javascript": "JavaScript",
	"json":       "JSON",
	"kotlin":     "Kotlin",
	"markdown":   "Markdown",
	"mermaid":    "Mermaid",
	"powershell": "PowerShell",
	"python":     "Python",
	"ruby":       "Ruby",
	"rust":       "Rust",
	"scss":       "SCSS",
	"shell":      "Shell",
	"sql":        "SQL",
	"swift":      "Swift",
	"typescript": "TypeScript",
	"xml":        "XML",
	"yaml":       "YAML",
}

// 常见别名先归一化到已知语言；plain/text/txt/plaintext 归到空串（纯文本）。
var cosWBCodeLanguageAliases = map[string]string{
	"c++":         "cpp",
	"cc":          "cpp",
	"cjs":         "javascript",
	"cxx":         "cpp",
	"gql":         "graphql",
	"h":           "c",
	"hpp":         "cpp",
	"htm":         "html",
	"js":          "javascript",
	"kt":          "kotlin",
	"kts":         "kotlin",
	"md":          "markdown",
	"mjs":         "javascript",
	"mts":         "typescript",
	"patch":       "diff",
	"plain":       "",
	"plaintext":   "",
	"ps":          "powershell",
	"ps1":         "powershell",
	"pwsh":        "powershell",
	"py":          "python",
	"rb":          "ruby",
	"rs":          "rust",
	"sh":          "shell",
	"shellscript": "shell",
	"svg":         "xml",
	"text":        "",
	"ts":          "typescript",
	"txt":         "",
	"yml":         "yaml",
	"zsh":         "shell",
}

// 常见但不在快捷列表里的语言显示名（与 Orca code-fence-language-label.ts 一致）。
var cosWBCodeExtraLabels = map[string]string{
	"arkts":         "ArkTS",
	"asm":           "Assembly",
	"assembly":      "Assembly",
	"astro":         "Astro",
	"bat":           "Batch",
	"batch":         "Batch",
	"clj":           "Clojure",
	"clojure":       "Clojure",
	"cmake":         "CMake",
	"cmd":           "Batch",
	"coffee":        "CoffeeScript",
	"coffeescript":  "CoffeeScript",
	"cs":            "C#",
	"csharp":        "C#",
	"csv":           "CSV",
	"cue":           "CUE",
	"dart":          "Dart",
	"docker":        "Dockerfile",
	"dockerfile":    "Dockerfile",
	"dotenv":        "dotenv",
	"elisp":         "Emacs Lisp",
	"elixir":        "Elixir",
	"elm":           "Elm",
	"env":           "dotenv",
	"erl":           "Erlang",
	"erlang":        "Erlang",
	"ets":           "ArkTS",
	"ex":            "Elixir",
	"exs":           "Elixir",
	"fish":          "Fish",
	"fortran":       "Fortran",
	"fs":            "F#",
	"fsharp":        "F#",
	"glsl":          "GLSL",
	"groovy":        "Groovy",
	"handlebars":    "Handlebars",
	"haskell":       "Haskell",
	"hbs":           "Handlebars",
	"hcl":           "HCL",
	"hlsl":          "HLSL",
	"hs":            "Haskell",
	"http":          "HTTP",
	"ini":           "INI",
	"j2":            "Jinja",
	"jinja":         "Jinja",
	"jinja2":        "Jinja",
	"jl":            "Julia",
	"json5":         "JSON5",
	"jsonc":         "JSONC",
	"jsonl":         "JSONL",
	"jsx":           "JSX",
	"julia":         "Julia",
	"latex":         "LaTeX",
	"less":          "Less",
	"lisp":          "Lisp",
	"lua":           "Lua",
	"make":          "Makefile",
	"makefile":      "Makefile",
	"matlab":        "MATLAB",
	"mdx":           "MDX",
	"ml":            "OCaml",
	"nginx":         "Nginx",
	"nim":           "Nim",
	"nix":           "Nix",
	"objc":          "Objective-C",
	"objective-c":   "Objective-C",
	"objective-cpp": "Objective-C++",
	"ocaml":         "OCaml",
	"odin":          "Odin",
	"perl":          "Perl",
	"php":           "PHP",
	"pl":            "Perl",
	"prisma":        "Prisma",
	"properties":    "Properties",
	"proto":         "Protobuf",
	"protobuf":      "Protobuf",
	"pug":           "Pug",
	"r":             "R",
	"regex":         "RegExp",
	"regexp":        "RegExp",
	"sass":          "Sass",
	"scala":         "Scala",
	"scheme":        "Scheme",
	"sol":           "Solidity",
	"solidity":      "Solidity",
	"svelte":        "Svelte",
	"tex":           "TeX",
	"tf":            "Terraform",
	"terraform":     "Terraform",
	"toml":          "TOML",
	"tsv":           "TSV",
	"tsx":           "TSX",
	"typst":         "Typst",
	"vb":            "Visual Basic",
	"verilog":       "Verilog",
	"vhdl":          "VHDL",
	"vim":           "Vim Script",
	"viml":          "Vim Script",
	"vue":           "Vue",
	"wasm":          "WebAssembly",
	"wat":           "WebAssembly",
	"wgsl":          "WGSL",
	"zig":           "Zig",
}

// cosWBCodeLanguageLabel 对齐 Orca getCodeFenceLanguageLabel：已知语言/别名显示标准名，
// 其它 fence 标签原样显示。注意 "text"/"plain"/"txt" 在 Orca 里显示为「纯文本」。
func cosWBCodeLanguageLabel(tag string) string {
	trimmed := strings.TrimSpace(tag)
	key := strings.ToLower(trimmed)
	if label, ok := cosWBCodeKnownLabels[key]; ok {
		return label
	}
	if alias, ok := cosWBCodeLanguageAliases[key]; ok {
		if label, ok := cosWBCodeKnownLabels[alias]; ok {
			return label
		}
	}
	if label, ok := cosWBCodeExtraLabels[key]; ok {
		return label
	}
	return trimmed
}
