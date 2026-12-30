# Raytone Edge Router 设计规范

适用界面：路由器后台（`pilot/console/index.html` + `app.css`）、个人门户（`cmd/edgeadmin/landing.html` + `landing.go`）、手机入网卡（`pilot/card.html` + `pilot/wifi.py`）、管理卡（`pilot/management_card.py`）。
生效日期：2026-12-25。规范文档与代码冲突时，以本文件确定的规则为准，并同步修正代码；令牌值以 `pilot/console/tokens.css` 为唯一事实来源。

## 1. 选型结论

**主规范：IBM Carbon Design System v11（Productive 类型组、2x Grid、Carbon Layout / Type / Motion 数值体系）。**
**品牌表达：沿用 Raytone 既有 navy `#182649` + gold `#dfae39`，Carbon 提供结构、比例、间距、圆角、字体与动效刻度。**

选择理由：

- 产品是“嵌入式路由器管理界面 + 浏览器门户 + 手机入网卡”，以浅色、信息密集、状态清晰的后台控制台为主，Carbon 的 Productive 风格正好面向高密度企业工具。
- 管理后台和个人门户统一使用白底、深蓝操作与金色进度，图标和分隔线配合留白区分信息层级。
- Carbon 提供完整、可追溯的开源数值刻度（Apache-2.0，无运行时 CDN），适合离线设备：CSS 变量直接内嵌，不依赖外部字体、图标库或 JS 框架。
- 其圆角分档（0/2/4/8/16/24/max）、2px 间距刻度、控制高度刻度和动效曲线足够覆盖本产品，不需要为单个页面发明数值。

参考实现（2026-12-25 核对 npm registry 与 Carbon 官方文档）：

- IBM Carbon Design System：<https://carbondesignsystem.com/>
- Carbon 2x Grid（断点 320 / 672 / 1056 / 1312 / 1584）：<https://carbondesignsystem.com/elements/2x-grid/overview/>
- `@carbon/layout` 11.65.0（spacing、border-radius、control heights）
- `@carbon/type` 11.73.0（productive type set）
- `@carbon/motion` 11.59.0（dur durations、easing）
- `@carbon/grid` 11.68.0（breakpoints）
- `@carbon/styles` 1.122.0（默认 focus ring 2px solid / offset -2px、层叠阴影参考）

Ant Design 只作为业务信息层级（页标题 → 分区卡片 → 表格/表单）的参考，不采用其品牌红/橙主色、6px/2px 圆角组合或 12 列栅格；Element Plus 的 `#409eff` 蓝和 4px 圆角会稀释现有 navy/gold 品牌，不采用；Tailwind 是工具框架而非设计系统，不引入。IBM Plex 字体只作为本机优先字族，不下载、不内嵌 woff。

## 2. 单一事实来源

- **令牌文件**：`pilot/console/tokens.css`（唯一维护点）。后台通过 `/tokens.css` 加载；门户模板由 `landing.go` 在服务端读取并注入 `<style nonce>`；手机入网卡由 `wifi.py` 在服务端替换 `@TOKENS@`；管理卡由 `management_card.py` 读取后拼入内联样式。
- 页面和组件代码中禁止新增 hex、`rem`/`em` 经验值、魔法圆角和魔法时长；需要新值时先加入 `tokens.css`，再在 `DESIGN.md` 登记用途，并在样式测试中补断言。
- 颜色使用语义令牌（`--color-text-secondary`、`--color-support-success`），不直接引用品牌色或原始色值；只有品牌 logo/插画等不可令牌化的资源例外。
- 令牌按“原始刻度 → 语义别名 → 组件”顺序使用；组件层不要反向定义一套平行变量。

当前接入状态：

| 界面 | 接入方式 | 状态 |
| --- | --- | --- |
| 路由器后台 | `/tokens.css` + `app.css` 变量映射 | 已接入；`app.css` 仍保留少数旧局部值，见 §11 |
| 个人门户 | 服务端读取 `tokens.css` 注入每个 `<style nonce>` | 已接入 |
| 手机入网卡 | `wifi.py` 读取 `tokens.css` 替换 `@TOKENS@` | 已接入 |
| 管理卡（A4 打印/分享） | `management_card.py` 读取 `tokens.css` 拼入 `<style>` | 已接入 |

## 3. 颜色

令牌定义在 `tokens.css`，下表是使用规则（对比度按 WCAG 2.x 相对亮度计算）：

| 语义 | 令牌 | 值 | 使用规则 |
| --- | --- | --- | --- |
| 页面底色 | `--color-bg-layer` | `#fff` | 管理后台和个人门户共用纯色背景；独立卡片页面可使用 `--gradient-page` |
| 品牌主色 | `--color-brand-navy` | `#182649` | 主按钮、标题强调、链接、focus ring；白底对比度 14.87 |
| 品牌辅助色 | `--color-brand-gold` | `#dfae39` | 进度条、装饰、插画高亮；白底对比度仅 2.05，**不得作为小字或唯一状态信息** |
| 主文本 | `--color-text-primary` | `#1d2028` | 正文与标题；白底 16.29 |
| 次文本 | `--color-text-secondary` | `#606a7d` | 辅助说明、表头、时间戳；白底 5.45，页面底色上 4.94（仅用于普通正文以上字号） |
| 弱化文本 | `--color-text-muted` | `#455777` | 占位符、次要标签；白底 7.28 |
| 卡片层 | `--color-bg-layer` / `--color-bg-layer-translucent` | `#fff` / `#ffffffbf` | 卡片、浮层、导航选中背景 |
| 表单底 | `--color-bg-field` | `#eff3fa` | 输入框、下拉框、只读信息条 |
| 悬停/选中 | `--color-bg-hover` / `--color-bg-selected` | `#f3f5fa` / `#e8effb` | 列表行悬停、当前项 |
| 边框 | `--color-border-subtle` / `--color-border-strong` / `--color-border-control` | `#263d6314` / `#dae1ed` / `#d7dfec` | 分隔线 / 卡片描边 / 控件描边 |
| 成功 | `--color-support-success` + `-bg` | `#08724e` / `#dff6ed` | 在线、已连接、完成；文字对 `-bg` 5.26 |
| 信息 | `--color-support-info` + `-bg` | `#295397` / `#e8effb` | 次要提示、B 卡标题 |
| 警告 | `--color-support-warning` + `-bg` | `#865709` / `#fff8ea` | 待处理、限额提醒；文字对 `-bg` 6.21 |
| 错误 | `--color-support-error` + `-bg` | `#b6441f` / `#fff2ed` | 失败、到期、危险操作说明；文字对 `-bg` 5.47 |
| 遮罩 | `--color-overlay` | `#13244240` | 模态遮罩、抽屉背景遮罩 |
| 焦点 | `--color-focus` | `#182649` | 全局 `:focus-visible` 描边，不得移除 |

规则：

1. **一个界面只使用一组浅色表面。** 后台和门户以白底、分隔线和留白组织信息，浅灰蓝用于表单、悬停和选中态。仅弹窗、菜单等浮层使用投影。
2. **状态不能只靠颜色。** 成功/警告/错误/在线状态必须同时有文字、图标或形状；金色进度条旁必须保留百分比文字。
3. 金色只做进度填充、插画和装饰；不要用金色写正文、表头或按钮文字。若需要“金色按钮”，使用 navy 实底 + 金色图标/描边，而不是金字。
4. 不引入新的蓝紫色强调色；链接与文字型动作统一 navy，使用 `--color-text-link`；`--color-support-info` 只用于信息态提示，不用于链接或静态正文标签（静态次要状态文字用 `--color-text-secondary`）。所有错误文字统一使用 `--color-support-error`，不写散值色。
5. 深色模式不在本期范围；本规范是浅色单主题。若未来新增深色主题，必须另建完整语义令牌映射，不通过 `filter: invert` 或局部覆盖实现。

## 4. 文字与数字

字体族：`--font-sans` 优先 `IBM Plex Sans` / `IBM Plex Sans SC`，本机不存在时回退 PingFang SC / Microsoft YaHei / system-ui；等宽与密钥使用 `--font-mono`（IBM Plex Mono → ui-monospace → Menlo → Consolas）。**不加载网络字体**，保证路由器离线可用。

| 角色 | 令牌组 | 字号 / 行高 / 字距 | 字重 | 用法 |
| --- | --- | --- | --- | --- |
| 页面主标题 | `--font-size-heading-04` / `--font-size-heading-03` | 28 / 36 / 0 或 20 / 28 / 0 | 600 | 后台和门户桌面标题，窄屏使用较小档 |
| 区块标题 | `--font-size-heading-02` | 16 / 22 / 0 | 600 | 卡片标题、导航分组、h2 |
| 指标大数字 | `--font-size-heading-05` | 32 / 40 / 0 | 600，`tabular-nums` | 门户可用 Token；手机断点降为 heading-04（28/36） |
| 手机卡标题 | `--font-size-heading-04` | 28 / 36 / 0 | 600 | 入网卡 SSID 名称（`h1`） |
| 正文 | `--font-size-body-01` | 14 / 20 / .16 | 400 | 说明段落、卡片正文 |
| 紧凑正文 | `--font-size-body-compact-01` | 14 / 18 / .16 | 400 | 表格、列表行、工具栏 |
| 小标签 | `--font-size-label-sm` | 12 / 16 / .32 | 400 | 辅助标签、表头、状态胶囊、页脚 |
| 按钮/控件标签 | `--font-size-label-02` | 14 / 18 / .16 | 400；主操作 600 | 按钮、导航项、下拉选项 |
| 密钥/代码 | `--font-size-code-01` | 12 / 16 / .32 | 400，等宽 | 代码块、Base URL；手机卡密钥可用 14/20 等宽提升可读性 |
| 迷你标题 | `--font-size-heading-compact-01` | 14 / 18 / .16 | 600 | 紧凑卡片/表格内的小标题 |

规则：

- 全站只用 400 与 600 两档字重（`--font-weight-regular` / `--font-weight-semibold`）；不使用 500/550/650/700/800 或 UA 默认粗体。`strong`、`b` 基础字重显式为 600，`small` 基础字号/行高显式为 label-sm（12/16），所有可见文本字号 ≥12px 且为刻度整数，不用 `clamp` 产生分数像素字号。中文标题不加负字距，不加全大写/斜体装饰。
- 字体大小不使用 `rem`、`em` 或视口单位随意缩放；字号必须来自上表。移动端输入控件（`select`、`textarea`、文本输入）保留 16px 字号，防止 iOS 自动缩放——这是对类型刻度的明确例外。
- 数字指标、金额、Token 数量使用 `font-variant-numeric: tabular-nums`；大数单位（K/M）与数字同一字号，不把单位缩小成上标。
- 标题层级按语义 `h1` → `h2` → `h3` 使用，不跳级，一个页面只保留一个语义 `h1`；根页面该 `h1` 为 `.srOnly`（不显示与导航重复的标题条），详情与下钻页该 `h1` 可见。

## 5. 间距、圆角、尺寸与层级

### 5.1 间距（Carbon spacing-01…13）

| 令牌 | 值 | 常用场景 |
| --- | --- | --- |
| `--spacing-01` / `--spacing-02` | 2 / 4px | 图标与角标微调、进度条圆角内缩 |
| `--spacing-03` | 8px | 图标与文字、标签内水平间距、同级按钮 gap |
| `--spacing-04` | 12px | 紧凑控件组、表单行内 gap |
| `--spacing-05` | 16px | 卡片内边距、表单垂直间距、移动端页边距 |
| `--spacing-06` | 24px | 标准卡片内边距、区块间距、桌面页边距 |
| `--spacing-07` | 32px | 大区块间距、卡片内容组间距 |
| `--spacing-08` | 40px | 后台主内容顶部留白、两栏栏间距 |
| `--spacing-10` | 64px | 页面底部呼吸空间 |

规则：新增布局只使用 2/4/8/12/16/24/32/40/48/64 档（即令牌）；不要新增 6/10/14/18/20/22/28 等散值。卡片内边距标准为 16（紧凑）或 24（舒适）；页面横向边距 24（桌面）/16（手机）。现有 `app.css` 中个别历史 14/18/20px 行内值在重构对应模块时替换为令牌，新增代码不得再写。

### 5.2 圆角（Carbon radius buckets）

| 令牌 | 值 | 用途 |
| --- | --- | --- |
| `--radius-00` | 0 | 表格单元、全宽分隔线、打印卡片 |
| `--radius-04` | 4 | 行内代码、标签内 chip |
| `--radius-08` | 8 | 按钮、输入框、下拉框、导航项、小型键盘胶囊 |
| `--radius-16` | 16 | 手机卡文章块、弹窗和菜单 |
| `--radius-24` | 24 | 大号浮层容器（仅少数） |
| `--radius-max` | 999999px | 状态胶囊、头像、圆点 |

不要使用 6/10/12/14/18/20px 等未定义圆角；整页视觉以 8–16px 为主，大圆角和全胶囊仅用于状态徽标。按钮圆角统一 `--radius-08`（手机顶部试用入口与模型区试用入口共用圆环播放符号与 8px 圆角按钮，不混用正圆实底盘）；自定义复选框统一 `--size-icon-sm`（16px）与 `--radius-04`（4px）。开关轨道使用中性 `--color-text-secondary` 与品牌 navy，不使用偏绿灰散值。

### 5.3 控件高度

| 令牌 | 值 | 用途 |
| --- | --- | --- |
| `--size-height-xs` | 24 | 仅图标按钮/复选框等非文本控件 |
| `--size-height-sm` | 32 | 紧凑表格内操作（不用于主操作） |
| `--size-height-md` | 40 | 桌面默认按钮、输入框、下拉框 |
| `--size-height-lg` | 48 | 触屏主操作、移动端按钮 |
| `--size-touch-min` | 48 | 触屏可点区域下限（可透明扩展热区，不一定要把视觉高度拉到 48） |

### 5.4 边框与阴影

- **卡片优先用 1px 描边而非厚阴影**：`background: var(--color-bg-layer)` 或半透明层，`border: 1px solid var(--color-border-subtle)`，必要时加 `--shadow-card`（近乎平坦的轻阴影）；不要同时叠加大阴影、彩色外发光和粗边框。
- 浮动菜单/下拉/弹窗使用 `--shadow-menu`；普通卡片不得使用菜单阴影。
- 不使用毛玻璃效果作为装饰；仅顶栏允许 `backdrop-filter: blur()` + 半透明背景，以保证滚动内容可读。
- 焦点态使用 2px 实线 `outline` + 2px `outline-offset`，不要以 `box-shadow` 或颜色变化替代键盘焦点。

## 6. 布局与响应式

Carbon 2x Grid 宏观断点：**小屏 320（`sm`）、中屏 672（`md`）、大屏 1056（`lg`）、超大 1312（`xlg`）、最大 1584（`max`）**。新页面和重构必须按这五档组织；CSS 变量不能用于 `@media` 条件，因此断点值直接写数字，但必须与 `tokens.css` 的 `--breakpoint-*` 一致。

页面结构：

- **后台**：顶栏和主区域同宽，最大 1080px。桌面左侧是单列图标导航，右侧是内容区，列间距 40px。≤1000px 时六个入口在内容上方横排一行，320px 宽也不需要横向滚动。概览和在线终端使用横向三栏指标，频段筛选以底线标出当前项。
- **个人门户**：最大宽度 1080px 居中。账号用量和接入信息左右并列，下方是模型列表；手机按阅读顺序排成一列。用留白与分隔线分组，不用整页渐变、卡片或阴影。用量与并发规则按需展开，网络安全提示始终可见。窄屏（≤640px）下 Base URL 与电脑配置页使用「标签行 + 值行」两行网格，URL 在值列左对齐单行展示，不拆出孤立路径尾行；标签与复制图标各自保持左边缘对齐。额度「待结算 / 已用完」提示只在用量汇总区保留一处完整状态与刷新入口，标题操作区不重复展示。窄屏模型行的 `code` 固定在第一行轨道顶端对齐（`grid-row:1`、`align-self:start`），行网格 `align-content:start`、`row-gap:0`、上下内边距 `--spacing-02` / `--spacing-01`，用量副行以 `margin-top:var(--spacing-01)`（2px）与模型 ID 分隔，有用量与无用量行的模型 ID 距行顶恒为 4px，用量副行可随折行自由增高、不与模型 ID 重叠也不溢出下缘；标题区「电脑配置链接」去掉右内边距，作为末项时复制图标右边缘与内容区右边界对齐，与右侧试用按钮相邻时间距为 `--spacing-03`（8px）。
- **手机入网卡**：最大宽度 720px；桌面 A/B 两列，≤672px 单列，二维码保持 1:1 且有最大宽度限制。
- **管理卡**：A4 打印友好，最大宽度 660px；打印时移除背景与阴影，保留 navy 顶边和文字层级。

现有组件在 1000 / 941 / 940 / 840 / 768 / 701 / 700 / 600 / 440 / 370 等宽度有更细的局部降级，这些是 `account-layout.test.cjs`、`console.test.cjs` 等布局测试覆盖的产品约束，不属于新的断点体系；重构时不得破坏这些宽度下的行为，也不要在新页面新增同类魔法断点。任何宽度都必须满足：`documentElement.scrollWidth <= innerWidth`（无横向滚动），触控目标 ≥48px，表格在自身容器内横向滚动而不撑破页面。

## 7. 组件配方

### 按钮

- **主操作**：`background: var(--color-brand-navy); color: var(--color-text-inverse); border: 1px solid var(--color-brand-navy)`，圆角 8，桌面高 40，字号 label-02 / 600；悬停加深/提亮一档（使用现有颜色或 `color-mix` 需兼容离线 Chrome，当前用透明度/既有 token），按下不位移超过 1px。
- **次操作**：文字按钮用白底、`--color-border-control` 描边和 navy 文字；列表中的图标操作默认无底色，悬停、按下或键盘聚焦时显示反馈。
- **图标操作**：图标已清楚表达动作时，不再并排重复可见文案。加号表示新增，铅笔表示编辑，齿轮表示设置，省略号打开更多操作，双页表示复制，三角表示试用。每项保留本地化 `aria-label`、悬停提示和键盘焦点，列表动作的读屏名称包含对象。列表行内次要图标操作在桌面精细指针下使用 `--list-action-size`（32×32px），其他情况至少 48×48px；主操作、导航与返回/关闭保持桌面 40px 高，触屏至少 48px。
- **危险操作**：字色/描边使用 `--color-support-error`，主按钮仍为 navy 底以免误触时产生误解；危险确认需文字说明后果，不单靠红色。
- 禁用态使用 `opacity: .45` + `cursor: not-allowed` + `aria-disabled`，不改变布局尺寸。

### 输入、下拉与表单

- 背景 `--color-bg-field`，1px `--color-border-control` 描边，圆角 8，高度 40；聚焦时 2px navy focus outline；错误时边框转 `--color-support-error`，下方 12px 错误文本 + 图标。
- 标签在上、辅助说明在下；占位符使用 `--color-text-muted`，不能替代标签。只读信息条（如 Base URL）同样用字段底和 8px 圆角，右侧放复制按钮。
- 移动端控件字号 ≥16px；桌面为 label-02 / body-01。
- 添加供应商整组任务（预置厂商、地区/套餐选择、自定义供应商 `#providers/add/custom`）统一使用 `#detail` 整页表单与 `< 返回` 路径，不混用模态弹窗；自定义表单从 `#providers/add` 进入并返回 `#providers/add`，深链直达可用。`.choices` 分段选项等宽、单行居中显示，协议选项使用并列短标签（`OpenAI Chat` / `Anthropic`）。`.vendorActions` 在 `#editor` 内使用非吸底操作栏（顶部 1px 分隔线、无负边距），按钮组右对齐且主按钮在最右，错误信息独占一行置于按钮上方。

### 卡片与区块

- 后台和门户的常规区块不包卡片。标题左对齐、状态或主操作右对齐。列表页主新建操作（`#create` 新建账号、`#addProvider` 添加供应商、`#addUplink` 添加 Wi-Fi）使用带可见文字和 `+` 图标的 `.primary.addAction`（`padding-inline:--spacing-05`、`gap:--spacing-02`，桌面高 40px、窄屏/触屏 ≥48px），不转成无文字的深色小方块：账号页放在列表工具条 `.accountBar`（左侧数量与重置说明 `.accountMeta`，按钮 `margin-left:auto` 右对齐），供应商与中继页放在紧贴列表上方的 `.listBar`（`#providerBar` / `#relayBar`，右对齐并与列表右边缘齐平），空态时移入对应空态操作容器（`#firstProvider` / `.relayStart`）。列表用细线分隔，次要说明按需展开；网络中断、权限变化和密钥风险必须在操作前可见。
- 卡片内不做多层卡片嵌套；需要分组时用 1px 分隔线或浅底字段条。数字指标卡使用大号数字 + 小标签，不把标签做成高饱和大色块。
- 列表行之间有 1px `--color-border-subtle` 或 `--color-border-strong` 分隔；整行可点击时提供 hover 底色和可见焦点，键盘 `:focus-visible` 描边画在整行 `<tr>` 上而非局部文字链接。顶栏品牌链接热区高度 ≥48px；额度状态「刷新」链接触控热区 ≥48×48px。
- 所有复选框（含 `.modelList` 分组模型列表）统一 `appearance:none`、16×16px、圆角 `--radius-04`（4px）、navy 底白勾，不再混用浏览器原生外观；折叠、展开与前进箭头统一 8px 盒、`--spacing-01`（2px）整数描边与 `--color-text-secondary` 令牌色，不写 `1.5px` 边框，所有 `summary` 关闭原生 marker。方向约定：层级展开（`.chevron`、`.accessModel`、`.supplierInfo`）收起时向右 `>`、展开时向下 `v`；原地手风琴（`.requestExpand`、`.agentSetup`）收起向下 `v`、展开向上 `^`。下拉框统一 `appearance:none` 加 CSS 双斜边箭头，右内边距预留 `34px` 避免文字压箭头。
- 后台模型用量表表头与数据共用列轨道对齐，「剩余 Token」表头与数据 `.quotaLabel` 同步带 `margin-left:var(--spacing-05)`（16px）左偏移并左对齐（表头左边缘与 `.quotaLabel` 文字左边缘差 ≤1px），与右对齐的「每日额度」表头文字间距 ≥24px；手机窄屏（`margin-left` 归零、`row-gap:0`）下各组标签与所属值间距统一 2px，组与组之间用 4px（次级数值行）/ 8px（额度块 `margin-top`）区分归属；「剩余 Token」标签独占一行（含无额度行），数值与百分比在下一行左右同排，进度条位于下方并与数值行保持精确 8px（`progress` 的 `margin-top:--spacing-03`），整行高度 ≤120px。

### 列表

- 桌面紧凑列表（仅 ≥1056px 且 `hover:hover`、`pointer:fine`、`not (any-pointer:coarse)`、`forced-colors:none`）：单行至少 40px（`--list-row-min`），双行或带品牌标识的行至少 48px（`--list-row-tall`），行内紧凑操作区 32×32px（`--list-action-size`）。其他宽度、粗指针、无悬停或强制颜色下三者均至少 48px，图标始终可见，主操作与导航不缩小。列间距 `--list-gap`、表格内边距 `--list-inset` 均为 8px。分隔用 `--list-rule`，副文用 `--list-detail`。高度随内容增长，不用固定高度截掉名称、密钥尾号、URL 或模型 ID。
- 表头与数据共用同一套列轨道和 `--list-inset`；一级列表的左右边缘与所在主内容区和页面标题对齐，嵌套详情可用内边距区分层级。标题、名称与文本左对齐，次数、Token、用量、信号、时长和数值使用 `tabular-nums` 并按列右对齐，表头数字与数据同边对齐。行内项目垂直居中，主副行起点与基线齐，开关、图标、进度条和操作槽位稳定对齐，缺少可选操作时保留空位。窄屏把使用量、来源、信道等移入副行；避免横向滚动。过长的列表保留滚动条，键盘焦点不得被列表边缘裁掉。
- 悬停和焦点只提示当前行，选中、展开和停用各自有独立标识。多选模型按来源分组并使用统一的令牌复选框；展开或收起详情不触发编辑或复制。排序后键盘焦点跟随同一网络，首尾仅提供有效方向。禁用的扫描结果保留原因。
- 密钥与模型的复制键固定在行末，编辑或试用在左侧。账号的更多菜单打开期间保留触发按钮。用量明细的成功、预留、错误码以文字表示，详情在对应请求下方展示。空数据、加载中、无匹配及失败分开显示。
- 用户端模型按模型 ID、今日请求和今日已用 Token 排列。手机把有用量的模型数据移到名称下方。复制及试用始终使用完整模型 ID，选择器保留系统键盘和触摸操作。

### 导航

- 主导航使用六个等高纯图标链接，桌面单列，移动端单排。每项至少 48×48，选中项使用 navy 实底、白色图标和 `aria-current="true"`，页面标题提供当前位置。六个根页面不显示与导航重复的大标题条（`h1` 使用 `.srOnly` 仅供屏幕阅读器读取，文案与导航 `aria-label` 一致，`document.title` 同步保留页面名）；详情页（`#detail`）及审计下钻视图（`#auditTitleBar`，仅在账号/会话下钻时显示，汇总态隐藏，Token 数值切换器放在「今日用量」行右侧 `.usageTools` 内）保留 `< 返回` 与可见 `h1`；设备型号 AX6000 作为概览插图下方的副信息（`.heroModel`），不作为页面标题。选中切换即时生效（`main nav a` 不做过渡或位移滑块动画），任意时刻有且仅有一个 navy 实底白图标项且等于 `aria-current="true"`，无中间残影、图标遮挡或结束帧配色跳变。详情页（含从其他页面进入的管理员热点 `#management`）保持来源根导航高亮，且返回目标与来源一致。
- 图标隐喻须对应业务语义：「无线中继」用双向对向箭头表达转发/中继，不用易被误读为本机无线设置的 Wi-Fi 扇形；顶栏「管理员热点」用上方 Wi-Fi 弧 + 下方锁体的组合表达受保护热点，不用盾牌对勾。
- 在线终端行的箭头指向本次连接，缺少会话时进入该账号的连接记录。账号名是独立链接；没有归属的终端不显示箭头。

### 后台和门户图标

- 分区和弹窗用标题分层，不配装饰图标。厂商标识保留原色，不加底框；未知模型用去掉供应商前缀后的名称首字母。操作符号用单色、圆端和圆角连接，复制成功用对勾。
- 图标沿用 [Carbon 图标尺寸](https://carbondesignsystem.com/elements/icons/usage/)：行内辅助图标 16px（`--size-icon-sm`）、常规操作 20px（`--size-icon-md`）、模型标识 24px（`--size-icon-lg`）。图标尺寸与点击区域分开。
- 模型行末始终是复制，能试用的模型在复制左侧加播放按钮。手机上的快捷试用和电脑配置链接与页标题同组，空间不足时换行。窄屏 `.mobile-copy` 去除水平内边距（`padding:0`），与试用按钮同行时由父级 `gap:--spacing-03` 保持 8px 间距，单独成行时图标右缘与内容右边界对齐。
- 仅在 ≥1056px 且支持悬停的精确指针设备上，次要图标随所在行悬停或键盘焦点显示，预留位置不变。触屏、强制颜色和小窗口常显。成功对勾保持到反馈结束，减少动态效果时立即切换。**例外（始终可见，不参与 hover 隐藏）**：供应商展开详情中的「设置」入口（`.supplierDetails>.line` 内图标）与门户手动接入区 `.action` 的复制图标。图标按钮 hover 底色使用 `--color-bg-hover`，`--color-bg-selected` 仅用于真正选中或展开态。
- 后台次要图标包括账号编辑和更多、接入地址与模型 ID 复制、密钥复制与更换、中继排序和设置。展开菜单期间保留入口。导航、新增、返回、开关、连接和断开、风险提示始终可见。门户对模型行的试用和复制使用悬停显隐规则；供应商设置入口与门户手动接入地址、电脑配置页的复制图标常显。

### 状态与徽标

- 胶囊圆角 `--radius-max`，背景使用对应的 `--color-support-*-bg`，文字使用对应前景色；必须带文字（如“未检测到连接”“无线中继已连接”），可选前置 8px 圆点。
- 状态颜色不跨语义复用：绿色只表示正常/成功，橙色只用于需注意的警告，红色只用于错误/到期。品牌金色不是警告色。
- 手机入网卡倒计时胶囊按有效期分三态：等待期（剩余 `>295` 秒，文案“请等 N 秒再连接”）用 `--color-support-info` / `--color-support-info-bg`；正常连接期（`60 < 剩余 ≤ 295` 秒）用成功绿；临期（`0 < 剩余 ≤ 60` 秒）用警告橙 `--color-support-warning` / `--color-support-warning-bg`，不得沿用成功绿；过期后移除胶囊并由 `h1`「入网卡已过期」与说明承接。倒计时元素不加 `role="status"` 避免每秒播报。

### 密钥、URL 与复制

- 等宽字体（`--font-mono`），字号 14/20 或 code-01 12/16；长 URL/密钥使用 `overflow-wrap: anywhere` 或 `word-break: break-all`，不截断密钥、不使用省略号隐藏关键字符。
- 复制图标与字段同一行；成功时变为对勾，并用 `role="status"` 播报结果。供应商密钥以掩码显示，页面载入后首次复制前须明确提示将复制完整明文。取消不能读取密钥或写入剪贴板。

### 弹窗、抽屉与通知

- 遮罩 `--color-overlay`；容器白底、圆角 16、`--shadow-menu`，内边距 24；标题 heading-02 / 600，操作按钮右对齐且主按钮在最右。
- 打开时焦点进入弹窗、Esc 关闭、关闭后焦点回到触发元素；通知使用 `role="status"` 或 `aria-live`，错误用 `role="alert"`。不新增无限循环动画或自动轮播。

### 二维码与手机卡特殊规则

- 二维码保持正方形和足够静区（至少 4 模块宽），不裁切、不加圆角遮罩；在 320px 宽下仍可完整显示。
- 手机卡密钥是唯一必须手动抄录的文本：等宽字体、不省略、不拆成多行单个字符；A/B 两个卡片的标题分别用 navy 与 `--color-support-info`，但主要区分手段是“A / B”字母和说明文字。
- 管理卡屏幕态为最大 660px 居中卡片，打印态白底、无阴影、保留 navy 顶边（`--spacing-02`）与页首金色状态点（`.brandDot`，8px）；打印断点避免卡片被跨页拆开。管理卡与入网卡的 margin/padding 只使用 `--spacing-*` 令牌（不写 `5vw`、`5%`、`4vh`）；管理卡内边距 24px、分区上下 16px、字段标签与下方值的间距（4px）小于其与上方值的间距（12px），标签字号统一 label-sm（12/16）。入网卡最大宽度 720px，过期态保留 `h1` 标题与说明段落层级。

## 8. 动效

令牌：`--duration-fast-01:70ms`、`fast-02:110ms`、`moderate-01:150ms`、`moderate-02:240ms`、`slow-01:400ms`、`slow-02:700ms`；曲线 `--ease-productive:cubic-bezier(0.2,0,0.38,0.9)` 用于控件/展开/收起，`--ease-expressive:cubic-bezier(0.4,0.14,0.3,1)` 仅用于品牌性小范围过渡。

- 悬停/焦点颜色变化用 70–110ms；按钮、开关等控件状态用 150ms；面板/下拉展开用 240ms；页面级过渡不超过 400ms。
- 不使用弹跳、弹簧、视差、3D 翻转、闪烁或无限循环动画；只有表达真实设备状态（如在线指示灯）可循环，且必须配文字状态。
- 所有动画必须在 `@media (prefers-reduced-motion: reduce)` 下关闭或立即结束；不得以动画隐藏关键信息，首屏内容在无动画时也必须完整可见。`app.css`、`app.js` 与门户模板中不直接书写字面量 `cubic-bezier(...)`，统一消费 `tokens.css` 的 `--ease-productive` / `--ease-expressive`。

## 9. 无障碍与质量门槛

1. 普通正文对比度 ≥4.5:1（已核对的 navy/白 14.87、主文本/白 16.29、次文本/白 5.45、次文本/页面底 4.94、弱化文本/白 7.28；状态文字/状态底 5.26–6.21）；金色/白 2.05 不用于正文、图标按钮或唯一状态指示。
2. 键盘可达：链接、按钮、输入、选择、弹窗关闭、复制操作均可 Tab 聚焦；统一可见 `:focus-visible` 描边，禁止 `outline: none` 且不提供替代焦点样式。
3. 语义：一个页面一个 `h1`；表单 label 关联；图标按钮有 `aria-label`；状态区域有 `aria-live`；弹窗有 `role="dialog"`、`aria-modal="true"`、可读标题，打开时焦点管理正确。
4. 触屏：移动端可交互元素热区 ≥48×48px；表格单元格内小按钮可通过容器 padding 补足，不缩小到不可点。
5. 文案使用简洁简体中文，英文切换时同步翻译；状态、数据含义和操作后果不能只靠图标或颜色，尤其是断开、停用、删除、撤销授权；数字与单位之间保持可读间距，中文与英文/数字之间不加多余空格。
6. 离线与安全：不引用外部 CSS/JS/字体/图片；门户内联 `<style>`/`<script>` 均带 CSP nonce；不允许内联事件处理器；所有资源由 Go 二进制内嵌或服务端生成。
7. 自检门槛：`go test ./cmd/edgeadmin` 与相关浏览器布局测试通过；在 1440×1000 与 390×844 真实视口（CDP `Emulation.setDeviceMetricsOverride`，不是仅改窗口大小）检查后台、门户、手机卡，确认无横向溢出、无文字重叠、触控尺寸达标；涉及打印的模板额外检查打印媒体样式。

## 10. 应该做 / 不要做

**应该做**

- 先查 `tokens.css`，再写样式；新增组件优先组合已有令牌和类名。
- 根列表页不显示重复导航名称的大标题条，直接进入工具条或内容；详情与下钻页沿用 `< 返回` + 标题 → 内容结构，保持每页一个视觉重点。
- 用 Carbon 的 8px 基准间距和 8/16 圆角建立节奏；状态用“颜色 + 文字/图标”双编码。
- 修改模板后同时跑 Go 测试与真实视口截图，检查 320/390/700/1000/1440 等关键宽度。
- 将新令牌写入 `tokens.css`、`DESIGN.md` 的对应表格和测试断言，三处同步。

**不要做**

- 不要手写新的颜色、字号、圆角、阴影、时长；不要从其他 UI 库复制组件样式或引入 CDN 依赖。
- 不要用金色写正文/表头/按钮文字；不要用大面积高饱和色块或渐变按钮。
- 不要在卡片里再套卡片，不要用重阴影、玻璃拟态、霓虹发光做“高级感”。
- 不要删除键盘焦点描边、缩小触控热区、用颜色作为唯一状态提示。
- 不要为了一个页面随意改现有媒体断点或导航宽度，导致布局测试和窄屏结构回归。

## 11. 项目例外与维护说明

- **旧页面残留值**：后台 `pilot/console/app.css` 与门户 `cmd/edgeadmin/landing.html` 中仍有少量迁移自旧版的局部数值（如移动端 14px 内边距、个别 `font-size:13px/15px` 等）。这些不是新基准；修改到对应规则时替换为令牌，新增规则不得再引入。令牌表中的数值是唯一目标值。
- **Apple HIG 覆盖**：本项目不采用 Apple HIG 作为主规范；Carbon 为主，品牌色沿用 Raytone。管理卡是打印/分享场景，允许白底与打印简化，但仍沿用相同字体层级与 navy/gold 语义。
- **移动端输入框 16px**：为规避 iOS Safari 聚焦缩放，输入控件在移动端保持 16px，即使标签令牌是 14px；这是有意保留的可用性例外。
- **断点**：宏观只认 320/672/1056/1312/1584；旧组件内部更细的换行阈值原样保留以通过既有布局测试，迁移时逐步收敛，不要继续扩散。
- **CSS 变量不能进 `@media`**：媒体查询中直接写像素值，但须与 `tokens.css` 的 `--breakpoint-*` 保持一致。
- **测试耦合**：`cmd/edgeadmin/landing_style_test.go` 会断言 `tokens.css` 与门户模板消费的令牌名；`pilot/console/console.test.cjs` 断言后台静态白名单。改动 `tokens.css` 令牌名或内嵌资源列表时必须同步更新测试与 `web.go` / `assets.go` / `preview.cjs`。
- **本地参考稿**：`.local/` 下的个人入网卡/管理卡 HTML 是设计参考样本（已被仓库 exclude），不是运行时模板；运行时以 `pilot/card.html`、`pilot/management_card.py` 为准。

## 12. 文件地图

| 文件 | 职责 |
| --- | --- |
| `pilot/console/tokens.css` | 唯一设计令牌源（颜色、类型、间距、圆角、高度、动效、断点参考） |
| `pilot/console/app.css` | 后台样式；文件末尾活动主题段消费 `tokens.css` |
| `pilot/console/index.html` | 后台页面；`app.css` 前加载 `tokens.css` |
| `pilot/console/preview.cjs` | 本地预览服务器；静态文件白名单必须包含 `tokens.css` |
| `cmd/edgeadmin/web.go` | 后台静态资源路由与 `Content-Type` 映射 |
| `cmd/edgeadmin/landing.go` | 读入 `console.Assets` 中的 `tokens.css`，以 `tokens` 模板函数注入 `<style nonce>` |
| `cmd/edgeadmin/landing.html` | 个人门户模板；所有颜色/圆角/字体使用令牌 |
| `cmd/edgeadmin/landing_style_test.go` | 门户令牌与资源约束测试 |
| `pilot/card.html` + `pilot/wifi.py` | 手机入网卡模板与生成逻辑（`@TOKENS@` 注入） |
| `pilot/management_card.py` | 管理卡/打印卡生成，内联同一套令牌 |
| `pilot/console/tokens.css` 注释与 `DESIGN.md` | 版本对齐：Carbon layout 11.65 / type 11.73 / motion 11.59 / grid 11.68；升级 Carbon 依赖时同步更新两处 |
