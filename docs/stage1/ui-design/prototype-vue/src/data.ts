import type { BoardPage, Leader, Meeting, Project, Secretary } from './types'

export const leaders: Leader[] = [
  {
    id: 'l1',
    slug: 'brave-alice',
    name: '林 leader',
    runtime: 'DSH',
    nodeId: 'node-mac-laptop',
    model: 'deepseek-v4.1-flash',
    status: 'busy',
    pending: { type: 'meeting', title: '月度回款对账', summary: '需要你确认：是否拉周 leader 一起对齐月度回款对账' },
    messages: [
      { id: 'm1', from: 'leader', name: '林 leader', text: '早上好。支付对账的需求我已经和林组对齐，需要你定一个范围。', at: '09:08', replies: [
        { id: 'm1-r1', name: '阿岚（niuma）', text: '范围建议先锁白天账，跨零点单独开一轮。', at: '09:12' },
        { id: 'm1-r2', name: '小北', text: '白天账的测试用例我这边齐了，可以随时跑。', at: '09:15' },
      ] },
      { id: 'm2', from: 'boss', name: '你', text: '先不包含，跨零点放下一轮。', at: '09:20' },
      { id: 'm3', from: 'leader', name: '林 leader', text: '收到，我把结论放到白板。', at: '09:21' },
      {
        id: 'm-req-1', from: 'leader', name: '林 leader', text: '月度回款对账这块想拉上周 leader 一起对一下。我发个会议请求，你确认后我们进会议室。', at: '09:30',
        card: {
          kind: 'meeting_request', id: 'mr-1', title: '月度回款对账',
          agenda: '1）确认月度回款对账的范围；2）对齐负责人和交付时间。',
          participantIds: ['l1', 'l2'], status: 'pending',
        },
      },
      {
        id: 'm-req-2', from: 'leader', name: '林 leader', text: '另外，拉取上周对账原始数据需要一次临时只读权限。', at: '09:35',
        card: {
          kind: 'approval', id: 'a2', title: '临时只读访问对账导出目录',
          why: '需要对账原始数据落在工作区之外，只能申请一次只读访问。',
          risk: '低：只读，执行完立即撤销。', status: 'pending',
        },
      },
    ],
  },
  {
    id: 'l2',
    slug: 'calm-panda',
    name: '周 leader',
    runtime: 'Codex',
    nodeId: 'node-linux-box',
    model: 'runtime 默认',
    status: 'busy',
    messages: [
      {
        id: 'm4', from: 'leader', name: '周 leader', unread: true, at: '11:00',
        text: '迁移脚本需要写工作区之外的目录，我判断需要你批一次越界操作。',
        card: { kind: 'approval', id: 'a1', title: '申请一次越界操作', why: '迁移脚本需要写工作区之外的目录，否则旧数据无法导入。', risk: '低：只写临时目录，执行完删除；需要授权一次。', status: 'pending' },
        replies: [
          { id: 'm4-r1', name: '小北', text: '只写临时目录的话风险可控，建议批准一次。', at: '11:02' },
          { id: 'm4-r2', name: '阿岚', text: '脚本会先 dry-run 一遍，确认路径再实际写入。', at: '11:06' },
        ],
      },
    ],
  },
  {
    id: 'l3',
    slug: 'quiet-heron',
    name: '陈 leader',
    runtime: 'Claude Code',
    nodeId: 'node-mac-laptop',
    model: 'claude-sonnet-4.6',
    status: 'idle',
    pending: { type: 'acceptance', title: 'R2：每月预算 + 月报', summary: '已自验，等待你验收' },
    messages: [
      { id: 'm5', from: 'leader', name: '陈 leader', text: 'R2 已自验完成，提交验收。证据和已知限制都在验收卡里。', at: '10:15' },
    ],
  },
  {
    id: 'l4',
    slug: 'sunny-fox',
    name: '赵 leader',
    runtime: 'Pi',
    nodeId: 'node-remote-lab',
    model: 'runtime 默认',
    status: 'idle',
    messages: [
      {
        id: 'm6', from: 'leader', name: '赵 leader', unread: true, at: '昨天',
        text: '办公室第一版已交付，今晚继续验证。',
        card: { kind: 'notice', id: 'n1', text: '办公室已交付第一版，今晚会继续验证。' },
      },
    ],
  },
]

export const projects: Project[] = [
  {
    id: 'p1',
    name: '家庭账本',
    description: '三个人用的家庭记账工具。',
    requirements: [
      {
        id: 'r1',
        leaderId: 'l1',
        title: 'R1：Excel 导入',
        status: 'done',
        goal: '把旧账本 Excel 导入为交易记录，字段不丢，导入前可预览。',
        criteria: '支持 .xlsx；字段映射可调整；重复行提示；导入后可回滚。',
        constraints: '只读导入，不改原文件。',
        tasks: [
          { id: 't0a', title: 'Excel 解析', status: 'done', owner: '阿岚', at: '3 天前', mr: 'MR !101', branch: 'main @ 0f2a1c3', detail: '解析 .xlsx 的 sheet/列头，保留原始行号；空行和合并单元格已在导入时提示。' },
          { id: 't0b', title: '字段映射预览', status: 'done', owner: '小北', at: '2 天前', mr: 'MR !104', branch: 'main @ 7b3d9e1', detail: '导入前展示字段映射和样例数据，可手动改目标字段。' },
          { id: 't0c', title: '重复行检测', status: 'done', owner: '木木', at: '昨天', mr: 'MR !108', branch: 'main @ 1a9bdee', detail: '按日期+金额+备注判重，重复行高亮但不阻塞导入。' },
        ],
      },
      {
        id: 'r2',
        leaderId: 'l1',
        title: 'R2：每月预算 + 月报',
        status: 'open',
        goal: '按类别设月度预算，超支当场提示；月报含两个图表和 JSON 导出。',
        criteria: '预算可设/可改；超支提示与首页标红；月报总计正确；导出 JSON 可用。',
        constraints: '零第三方依赖；图表自己画。',
        tasks: [
          { id: 't1', title: '预算数据模型', status: 'done', owner: '阿岚', at: '昨天', mr: 'MR !112', branch: 'main @ 3c8f2b0', detail: '预算按 category + month 建唯一键，支持软删除和历史版本。' },
          { id: 't2', title: '超支提示与首页标红', status: 'in_progress', owner: '小北', at: '今天 09:40', mr: 'MR !116 (draft)', branch: 'feat/budget-overrun', detail: '记一笔后按 category 累计当月支出，超过预算时在表单和首页同时提示。' },
          { id: 't3', title: '月报图表', status: 'blocked', owner: '木木', at: '今天 10:10', detail: '图表数据已齐，但月报导出格式未定；等财务口径确认后继续。' },
          { id: 't4', title: 'JSON 导出', status: 'backlog', owner: '未分配', at: '—', detail: '按需求导出月报 JSON，包含 budget、actual、variance 三个字段。' },
        ],
      },
      {
        id: 'r3',
        leaderId: 'l2',
        title: 'R3：家庭共享',
        status: 'open',
        goal: '允许家庭成员加入同一本账，按人区分记录并共享分类。',
        criteria: '可邀请成员；成员记账有署名；分类共享；权限只读/可写可控。',
        constraints: '不做实时同步；先做同一局域网。',
        tasks: [
          { id: 't5', title: '成员邀请', status: 'backlog', owner: '未分配', at: '—', detail: '生成一次性邀请链接，成员接受后加入同一本账。' },
          { id: 't6', title: '记录署名', status: 'backlog', owner: '未分配', at: '—', detail: '每条记录展示记账人；成员只能改自己的记录。' },
          { id: 't7', title: '共享分类', status: 'backlog', owner: '未分配', at: '—', detail: '分类对全体成员可见，新增分类需要 owner 确认。' },
        ],
      },
    ],
  },
  { id: 'p2', name: '个人站点', description: '个人作品和文章。', requirements: [] },
]

export const boardPages: BoardPage[] = [
  {
    id: 'p1', title: '范围', blocks: [
      { id: 'b1', type: 'heading', text: '这一轮只做白天对账' },
      { id: 'b2', type: 'paragraph', text: '跨零点对账的成本主要在时区边界测试和财务口径确认；放到下一轮。' },
      { id: 'b3', type: 'table', text: '| 选项 | 成本 | 风险 |\n| --- | --- | --- |\n| A 只做白天 | 低 | 下一轮还要再改 |\n| B 一起做跨零点 | 高 | 财务口径未确认 |' },
      { id: 'b4', type: 'list', text: '- 范围：白天对账\n- 验收：同一交易日\n- 不做：跨零点、时区边界' },
    ],
  },
  {
    id: 'p2', title: '方案', blocks: [
      { id: 'b5', type: 'paragraph', text: '对账流程先收单、再按交易日汇总，最后生成日结；跨零点由下一轮单独处理。' },
      { id: 'b6', type: 'diagram', text: '收单 → 对账 → 生成日结' },
    ],
  },
  {
    id: 'p3', title: '风险', blocks: [
      { id: 'b7', type: 'paragraph', text: '当前最大风险是财务口径未确认；另外跨零点测试需要额外一轮。' },
      { id: 'b8', type: 'list', text: '- 口径：等财务确认\n- 测试：时区边界下一轮\n- 回滚：保留上一版日结' },
    ],
  },
  {
    id: 'p4', title: '待讨论', blocks: [
      { id: 'b9', type: 'paragraph', text: '待讨论：跨零点对账是否纳入下一轮；财务口径确认前不进入方案。' },
      { id: 'b10', type: 'list', text: '- 等财务确认口径\n- 评估时区边界测试成本\n- 决定下一轮范围' },
    ],
  },
]

export const meetingMessages = [
  { id: 'mm1', name: '林 leader', text: '跨零点对账有两处成本：时区边界测试、财务口径确认。', at: '10:00', replies: [
    { id: 'mm1-r1', name: '小北', text: '时区边界可以补两组用例，成本约半天。', at: '10:02' },
    { id: 'mm1-r2', name: '木木', text: '财务口径要等月底对账，今天定不了。', at: '10:04' },
  ] },
  { id: 'mm2', name: '林 leader', text: 'A：这一轮只做白天，快；B：一起做，慢但完整。我建议 A，风险是下一轮还要再改一次。', at: '10:01' },
  { id: 'mm3', name: '阿岚（niuma）', text: '时区边界测试我估 1 天；如果只做白天，这轮可以省掉。', at: '10:03' },
]

export const acceptance = {
  title: 'R2：每月预算 + 月报',
  summary: '按类别设置月度预算；超支在记账当场提示并在首页标红；月报含两个内联 SVG 图表；支持 JSON 导出。',
  verify: ['打开首页，设置「餐饮」预算 1000；', '记一笔 1200，确认当场提示超支；', '进入月报页，确认两个图表与总计正确。'],
  evidence: ['部署地址 http://10.53.44.15:41001/', 'main @ 1a9bdee', 'QA 报告：API 78/78、UI 36/36'],
  limits: '仅内网地址，出门打不开；未上真机。',
}


/** Global meetings are pulled out of leader rooms and live in the 会议 space. */
export const meetings: Meeting[] = [
  {
    id: 'mtg-3',
    title: '办公室交付对齐',
    status: 'open',
    participantIds: ['l4'],
    createdAt: '今天 10:30',
    preMeetingSites: { boss: 'boss', l4: 'leader:l4' },
    state: {
      pageId: 'p1',
      draft: '',
      chatOpen: false,
      messages: [
        { id: 'mm-6', name: 'Old Humpy', from: 'secretary', role: 'secretary', text: '议程：办公室第一版的验收范围和遗留项。', at: '10:30' },
        { id: 'mm-7', name: '赵 leader', from: 'leader', role: 'leader', text: '第一版已交付，今晚继续验证；先把范围确认一下。', at: '10:31' },
      ],
    },
  },
  {
    id: 'mtg-1',
    title: '支付对账跨零点范围',
    status: 'closed',
    participantIds: ['l1', 'l2'],
    projectId: 'p1',
    requirementId: 'r1',
    createdAt: '今天 09:30',
    closedAt: '今天 09:55',
    minutes: '结论：本轮只做白天对账；跨零点放到下一轮。未决：财务口径由林 leader 本周五前确认。',
    preMeetingSites: { boss: 'boss', l1: 'leader:l1', l2: 'leader:l2' },
    state: {
      pageId: 'p3',
      draft: '',
      chatOpen: false,
      messages: [
        { id: 'mm-1', name: 'Old Humpy', from: 'secretary', role: 'secretary', text: '议程：1）跨零点对账是否纳入本轮；2）财务口径和时区边界测试成本。请按顺序给结论。', at: '09:30' },
        { id: 'mm-2', name: '林 leader', from: 'leader', role: 'leader', text: '跨零点对账有两处成本：时区边界测试、财务口径确认。我建议这一轮只做白天对账。', at: '09:31' },
        { id: 'mm-3', name: '周 leader', from: 'leader', role: 'leader', text: '财务口径要等月底才能确认；一起做跨零点会拖慢这一轮。', at: '09:33' },
        { id: 'mm-4', name: 'Old Humpy', from: 'secretary', role: 'secretary', text: '已记录未决项：财务口径。会前请 boss 确认是否带着这个未决项结束。', at: '09:34' },
      ],
    },
  },
  {
    id: 'mtg-2',
    title: 'Q4 结算口径对齐',
    status: 'closed',
    participantIds: ['l1', 'l2'],
    projectId: 'p1',
    createdAt: '昨天 15:00',
    closedAt: '昨天 16:40',
    preMeetingSites: { boss: 'boss', l1: 'leader:l1', l2: 'leader:l2' },
    state: {
      pageId: 'p1',
      draft: '',
      chatOpen: false,
      messages: [
        { id: 'mm-5', name: 'Old Humpy', from: 'secretary', role: 'secretary', text: '会议已结束。结论：跨零点对账放到下一轮；财务口径由林 leader 本周五前确认。', at: '16:40' },
      ],
    },
    minutes: '结论：本轮只做白天对账；跨零点放到下一轮。未决：财务口径由林 leader 在周五前确认。负责人：林 leader、周 leader。',
  },
]

/** The global singleton secretary. Its site always mirrors boss's site. */
export const secretary: Secretary = {
  id: 'secretary',
  name: 'Old Humpy',
  runtime: 'DSH',
  nodeId: 'node-mac-laptop',
  model: 'deepseek-v4.1-flash',
  prompt: '你是 boss 的秘书：把 boss 的指令整理成给 leader 的 prompt；替 boss 追踪每个 leader 的状态；在会上控场、记录结论与未决项；用 secretary-duty 的方法工作。',
  skills: ['secretary-duty'],
  status: 'idle',
  messages: [
    { id: 'sec-1', from: 'secretary', name: 'Old Humpy', text: '早上好。周 leader 的越界审批已经放到他的 Leader 房间里；林 leader 想约你和周 leader 对齐支付对账范围。', at: '09:28' },
    { id: 'sec-2', from: 'boss', name: '你', text: '先看周那边的审批，其他等会儿。', at: '09:29' },
    { id: 'sec-3', from: 'secretary', name: 'Old Humpy', text: '好。我记着两件事：周 leader 的审批待你裁决；林 leader 的会议请求待你确认。要我现在汇总一下说明吗？', at: '09:31', unread: true },
  ],
}
