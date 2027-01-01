package app

// 看板按 COS 租户隔离（2026-12-28 创始人：「无人车账号进去看板还是盛包的数据」）：
// - 每个租户一条自己的看板：「承诺 OS 跟进 · 盛包」「承诺 OS 跟进 · 无人车」…；
// - 历史共享板「承诺 OS 跟进」归盛包并原地改名（保留卡片/对话）；
// - 无人车首次建板时把旧板里无人车卡片复制过去（保留标题/正文/最近回复/列），之后互不串数据；
// - 从 COS 进看板或看板页发现当前是别的租户的承诺 OS 跟进板时，自动切到当前租户的板；
// - 交看板/看板状态同步全部读写当前租户的板。

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

const cosBoardBase = "承诺 OS 跟进"

// 默认运行位置解析依赖以下可注入变量，测试不依赖真实 home / 仓库目录。
var (
	cosBoardGetwd       = os.Getwd
	cosBoardUserHomeDir = os.UserHomeDir
	cosBoardDirExists   = func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && fi.IsDir()
	}
	cosBoardGitCommonDir = func(dir string) (string, error) {
		out, err := exec.Command("git", "-C", dir, "rev-parse", "--git-common-dir").Output()
		return strings.TrimSpace(string(out)), err
	}
)

// cosBoardDefaultRunCtx 解析默认运行位置（cwd, agent=pi）。
// 多租户 Alma 用独立数据目录，租户 store 里没有历史板可继承 cwd，需要兜底：
// 优先当前进程所在 git 仓库的主仓库根（进程 cwd 可能是 worktree：--git-common-dir
// 指向主仓库的 .git，相对路径先拼 cwd，取父目录即主仓库根）；拿不到就退回进程
// cwd；再不行退回 home+commitment-os（存在时）。解析不出 cwd 返回空串，调用方不得写空 cwd。
func cosBoardDefaultRunCtx() (cwd, agent string) {
	if wd, err := cosBoardGetwd(); err == nil {
		wd = strings.TrimSpace(wd)
		if wd != "" {
			if common, gerr := cosBoardGitCommonDir(wd); gerr == nil {
				common = strings.TrimSpace(common)
				if common != "" {
					if !filepath.IsAbs(common) {
						common = filepath.Join(wd, common)
					}
					root := filepath.Dir(filepath.Clean(common))
					if root != "" && root != "." && root != string(filepath.Separator) {
						return root, "pi"
					}
				}
			}
			if cosBoardDirExists(wd) {
				return wd, "pi"
			}
		}
	}
	if home, err := cosBoardUserHomeDir(); err == nil {
		home = strings.TrimSpace(home)
		if home != "" {
			p := filepath.Join(home, "commitment-os")
			if cosBoardDirExists(p) {
				return p, "pi"
			}
		}
	}
	return "", ""
}

func cosBoardShortLabel(tname, tenant string) string {
	n := strings.TrimSpace(tname)
	switch {
	case strings.Contains(n, "无人车"):
		return "无人车"
	case strings.Contains(n, "盛包"):
		return "盛包"
	case n != "":
		r := []rune(n)
		if len(r) > 12 {
			r = r[:12]
		}
		return string(r)
	case len(tenant) >= 6:
		return tenant[len(tenant)-6:]
	}
	return "默认"
}

func cosBoardNameForTenant(tenant, tname string) string {
	return cosBoardBase + " · " + cosBoardShortLabel(tname, tenant)
}

func cosBoardIsManagedName(name string) bool {
	return name == cosBoardBase || strings.HasPrefix(strings.TrimSpace(name), cosBoardBase+" · ")
}

func cosBoardCardIsUnmanned(cd bdCard) bool {
	if ref, ok := cosBoardRefFromCard(cd); ok && ref.Kind == "unmanned" {
		return true
	}
	t := strings.TrimSpace(cd.Title)
	return strings.HasPrefix(t, "无人车")
}

// cosBoardEnsureTenantBoard 找到/创建当前租户的承诺 OS 跟进看板。
// 盛包沿用历史板并改名；无人车新建板并复制旧板里的无人车卡片（不删旧卡，保留对话）。
// 串行执行：连续点两条「交看板」时不会并发各建一块同名板，后一个请求会拿到已建好的板。
var cosBoardEnsureMu sync.Mutex

func (a *App) cosBoardEnsureTenantBoard(bd *bdState, tenant, tname string) (*bdBoard, error) {
	cosBoardEnsureMu.Lock()
	defer cosBoardEnsureMu.Unlock()
	if bd == nil {
		return nil, fmt.Errorf("看板服务未连接")
	}
	if bd.be == nil {
		bd.be = a.bdBackend(bd)
	}
	if bd.be == nil {
		return nil, fmt.Errorf("看板服务未连接（Herdr 未就绪）")
	}
	target := cosBoardNameForTenant(tenant, tname)
	var list struct {
		Boards []bdBoard `json:"boards"`
	}
	if err := a.bdCall(bd, http.MethodGet, bdPath(), nil, &list); err != nil {
		return nil, err
	}
	var legacy *bdBoard
	runCwd, runAgent := "", ""
	for i := range list.Boards {
		b := &list.Boards[i]
		if strings.TrimSpace(b.Name) == cosBoardBase {
			legacy = b
		}
		if runCwd == "" && strings.TrimSpace(b.Cwd) != "" {
			runCwd, runAgent = b.Cwd, b.Agent
		}
	}
	// 看板能解析到运行位置（workspace 或 cwd）时自动继承/补齐；桌面端可在卡片点开始时
	// 直接跑 Agent。Web/云端进程没有本地工作目录（cwd 解析为空）时不阻塞「交看板」：
	// 看板与卡片先正常建好用于跟进，之后点「开始」再由服务端明确提示设置运行位置。
	// （2027-01-01 创始人反馈「点击交给看板没反馈」：原逻辑因没有默认 cwd 直接拒绝建板。）
	var defaultCwd, defaultAgent string
	defaultResolved := false
	defaultRunCtx := func() (string, string) {
		if !defaultResolved {
			defaultCwd, defaultAgent = cosBoardDefaultRunCtx()
			defaultResolved = true
		}
		return defaultCwd, defaultAgent
	}
	ensureRunCtx := func(b bdBoard) (bdBoard, error) {
		if strings.TrimSpace(b.Cwd) != "" || strings.TrimSpace(b.Workspace) != "" {
			return b, nil
		}
		cwd, agent := runCwd, runAgent
		if strings.TrimSpace(cwd) == "" {
			cwd, agent = defaultRunCtx()
		}
		if strings.TrimSpace(agent) == "" {
			agent = "pi"
		}
		if strings.TrimSpace(cwd) == "" {
			// 不写空 cwd；已有板照常返回，后续加卡/打开看板不受影响。
			return b, nil
		}
		patch := map[string]any{"cwd": cwd}
		if strings.TrimSpace(b.Agent) == "" && strings.TrimSpace(agent) != "" {
			patch["agent"] = agent
		}
		var out struct {
			Board bdBoard `json:"board"`
		}
		if err := a.bdCall(bd, http.MethodPatch, bdPath(b.ID), patch, &out); err != nil {
			return b, fmt.Errorf("补看板 %q 运行位置失败：%w", b.Name, err)
		}
		if out.Board.ID != "" {
			return out.Board, nil
		}
		b.Cwd = cwd
		if strings.TrimSpace(b.Agent) == "" {
			b.Agent = agent
		}
		return b, nil
	}
	for i := range list.Boards {
		if strings.TrimSpace(list.Boards[i].Name) == target {
			b, err := ensureRunCtx(list.Boards[i])
			if err != nil {
				return nil, err
			}
			return &b, nil
		}
	}
	// 盛包：把历史共享板原地改名为「承诺 OS 跟进 · 盛包」，保留既有卡片与对话。
	if legacy != nil && strings.HasSuffix(target, " · 盛包") {
		var renamed struct {
			Board bdBoard `json:"board"`
		}
		if err := a.bdCall(bd, http.MethodPatch, bdPath(legacy.ID), map[string]any{"name": target}, &renamed); err != nil {
			return nil, err
		}
		if renamed.Board.ID != "" {
			renamed.Board.Name = target
			b, err := ensureRunCtx(renamed.Board)
			if err != nil {
				return nil, err
			}
			return &b, nil
		}
		legacy.Name = target
		b, err := ensureRunCtx(*legacy)
		if err != nil {
			return nil, err
		}
		return &b, nil
	}
	// 其他租户（含无人车）：新建自己的板，不共享 legacy；能解析运行位置就继承/带上，
	// 解析不到（Web 无本地文件系统）就只建看板本体，不写空 cwd。
	createCwd, createAgent := runCwd, runAgent
	if strings.TrimSpace(createCwd) == "" {
		createCwd, createAgent = defaultRunCtx()
	}
	if strings.TrimSpace(createAgent) == "" {
		createAgent = "pi"
	}
	req := map[string]any{"name": target, "parallel": 0}
	if strings.TrimSpace(createCwd) != "" {
		req["cwd"] = createCwd
		req["agent"] = createAgent
	}
	var created struct {
		Board bdBoard `json:"board"`
	}
	if err := a.bdCall(bd, http.MethodPost, bdPath(), req, &created); err != nil {
		return nil, err
	}
	board := created.Board
	if board.ID == "" {
		board.ID = ""
		board.Name = target
		return &board, nil
	}
	// 无人车板：复制旧板中无人车相关卡片（标题/正文/列/最近一次回复），让新板开局有内容且不含盛包订单。
	if strings.HasSuffix(target, " · 无人车") && legacy != nil {
		var detail struct {
			Board bdBoard  `json:"board"`
			Cards []bdCard `json:"cards"`
		}
		if err := a.bdCall(bd, http.MethodGet, bdPath(legacy.ID), nil, &detail); err == nil {
			for _, cd := range detail.Cards {
				if !cosBoardCardIsUnmanned(cd) {
					continue
				}
				body := cd.Body
				if strings.TrimSpace(cd.LastReply) != "" {
					body += "\n\n最近一次结果（从历史共享板迁移附带）：\n" + cd.LastReply
				}
				col := strings.ToLower(strings.TrimSpace(cd.Column))
				if col == "" {
					col = "todo"
				}
				if col == "doing" {
					col = "todo"
				}
				req := map[string]any{"title": cd.Title, "body": body, "column": col}
				if cd.Agent != "" {
					req["agent"] = cd.Agent
				} else if runAgent != "" {
					req["agent"] = runAgent
				}
				if cd.Cwd != "" {
					req["cwd"] = cd.Cwd
				} else if runCwd != "" {
					req["cwd"] = runCwd
				}
				if cd.Workspace != "" {
					req["workspace"] = cd.Workspace
				}
				if err := a.bdCall(bd, http.MethodPost, bdPath(board.ID, "cards"), req, nil); err != nil {
					// 单卡复制失败不挡建板；用户在无人车板里可再交看板。
					continue
				}
			}
		}
	}
	return &board, nil
}

// cosBoardFindTenantBoard 只读找当前租户的看板（不存在返回 nil，不建板）。
func (a *App) cosBoardFindTenantBoard(bd *bdState, tenant, tname string) (*bdBoard, error) {
	if bd == nil {
		return nil, fmt.Errorf("看板服务未连接")
	}
	if bd.be == nil {
		bd.be = a.bdBackend(bd)
	}
	if bd.be == nil {
		return nil, fmt.Errorf("看板服务未连接（Herdr 未就绪）")
	}
	target := cosBoardNameForTenant(tenant, tname)
	var list struct {
		Boards []bdBoard `json:"boards"`
	}
	if err := a.bdCall(bd, http.MethodGet, bdPath(), nil, &list); err != nil {
		return nil, err
	}
	for i := range list.Boards {
		n := strings.TrimSpace(list.Boards[i].Name)
		if n == target || (target == cosBoardBase+" · 盛包" && n == cosBoardBase) {
			b := list.Boards[i]
			return &b, nil
		}
	}
	return nil, nil
}

// cosBoardAutoSelectForTenant 看板页发现当前显示的是别的租户的「承诺 OS 跟进」板时自动切到
// 当前 COS 租户的板（只在 managed 看板上自动切，不抢用户自己选的其他看板）。
var cosBoardAutoKey string

func (a *App) cosBoardAutoSelectForTenant(st *bdState) {
	if st == nil || !st.probed {
		return
	}
	s := cosMainSt
	if s == nil || s.client == nil {
		return
	}
	tenant, tname := s.client.tenantInfo()
	if tenant == "" {
		return
	}
	target := cosBoardNameForTenant(tenant, tname)
	cur := st.board()
	if cur != nil {
		if strings.TrimSpace(cur.Name) == target && (strings.TrimSpace(cur.Cwd) != "" || strings.TrimSpace(cur.Workspace) != "") {
			return
		}
		if !cosBoardIsManagedName(cur.Name) {
			return
		}
	}
	key := tenant + "|" + st.boardID
	if cosBoardAutoKey == key {
		return
	}
	cosBoardAutoKey = key
	bd := st
	go func() {
		board, err := a.cosBoardEnsureTenantBoard(bd, tenant, tname)
		a.update(func() {
			cosBoardAutoKey = ""
			if err != nil || board == nil || board.ID == "" {
				if s != nil {
					s.note = "看板按租户切换失败：" + func() string {
						if err != nil {
							return err.Error()
						}
						return "未找到看板"
					}()
				}
				return
			}
			a.bdSelectOf(bd, board.ID)
			a.bdRefreshListOf(bd)
			a.cosBoardSyncEnsure(s, true)
		})
	}()
}
