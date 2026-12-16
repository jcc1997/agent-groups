export interface KnowledgeNode {
  id: string
  name: string
  type: 'folder' | 'file'
  depth: number
  meta?: string
  parent?: string
}

export interface KnowledgeFile {
  id: string
  name: string
  type: 'markdown' | 'csv' | 'pdf'
  meta: string
  html: string
}

export const knowledgeTree: KnowledgeNode[] = [
  { id: 'docs', name: 'docs', type: 'folder', depth: 0 },
  { id: 'readme', name: 'README.md', type: 'file', depth: 1, parent: 'docs', meta: '项目说明与运行方式' },
  { id: 'decisions', name: '决策记录.md', type: 'file', depth: 1, parent: 'docs', meta: '预算/导入相关决策' },
  { id: 'requirements', name: 'requirements', type: 'folder', depth: 1, parent: 'docs' },
  { id: 'r2', name: 'R2-预算与月报.md', type: 'file', depth: 2, parent: 'requirements', meta: '需求目标与验收' },
  { id: 'r3', name: 'R3-家庭共享.md', type: 'file', depth: 2, parent: 'requirements', meta: '需求目标与验收' },
  { id: 'data', name: 'data', type: 'folder', depth: 0 },
  { id: 'import-map', name: '导入字段映射.csv', type: 'file', depth: 1, parent: 'data', meta: 'Excel 字段映射' },
  { id: 'acceptance', name: 'acceptance', type: 'folder', depth: 0 },
  { id: 'qa-report', name: 'R2-QA报告.pdf', type: 'file', depth: 1, parent: 'acceptance', meta: 'QA 验收报告' },
]

export const knowledgeFiles: Record<string, KnowledgeFile> = {
  readme: {
    id: 'readme',
    name: 'README.md',
    type: 'markdown',
    meta: '项目说明与运行方式',
    html: `<h1>家庭账本</h1>
<p>三个人用的本地记账工具：导入旧账本、按月设预算、看月报。数据只保存在本地 <code>~/.agent-groups</code>。</p>
<h2>运行方式</h2>
<pre><code>npm install
npm run dev</code></pre>
<h2>目录</h2>
<ul><li><code>docs/</code> 项目说明与决策记录</li><li><code>requirements/</code> 需求目标与验收标准</li><li><code>data/</code> 导入映射与样例数据</li></ul>
<h2>约束</h2>
<p>零第三方依赖；图表自己画；不接银行接口。</p>`,
  },
  decisions: {
    id: 'decisions',
    name: '决策记录.md',
    type: 'markdown',
    meta: '预算/导入相关决策',
    html: `<h1>决策记录</h1>
<h2>2026-11-24 · 跨零点对账</h2>
<p>本轮只做白天对账。跨零点需要额外的时区边界测试和财务口径确认，放到下一轮。</p>
<h2>2026-11-25 · 预算口径</h2>
<p>预算按「分类 + 月份」建唯一键；超支提示以当月累计支出为准，不按单笔金额判断。</p>
<h2>2026-11-26 · 导入策略</h2>
<p>导入只读原 Excel，重复行高亮但不阻塞；导入后支持整批回滚。</p>`,
  },
  r2: {
    id: 'r2',
    name: 'R2-预算与月报.md',
    type: 'markdown',
    meta: '需求目标与验收',
    html: `<h1>R2：每月预算 + 月报</h1>
<p><strong>状态：</strong>进行中 · <strong>负责 leader：</strong>Brave Alice</p>
<h2>目标</h2><p>按类别设月度预算，超支当场提示；月报含两个图表和 JSON 导出。</p>
<h2>验收标准</h2><ul><li>预算可设 / 可改</li><li>超支提示与首页标红</li><li>月报总计正确</li><li>JSON 导出可用</li></ul>
<h2>硬约束</h2><p>零第三方依赖；图表自己画。</p>`,
  },
  r3: {
    id: 'r3',
    name: 'R3-家庭共享.md',
    type: 'markdown',
    meta: '需求目标与验收',
    html: `<h1>R3：家庭共享</h1>
<p><strong>状态：</strong>进行中 · <strong>负责 leader：</strong>Calm Oscar</p>
<h2>目标</h2><p>允许家庭成员加入同一本账，按人区分记录并共享分类。</p>
<h2>验收标准</h2><ul><li>可邀请成员</li><li>成员记账有署名</li><li>分类共享</li><li>权限只读 / 可写可控</li></ul>
<h2>硬约束</h2><p>不做实时同步；先做同一局域网。</p>`,
  },
  'import-map': {
    id: 'import-map',
    name: '导入字段映射.csv',
    type: 'csv',
    meta: 'Excel 字段映射',
    html: `<h1>导入字段映射.csv</h1>
<table><thead><tr><th>Excel 列</th><th>目标字段</th><th>必填</th></tr></thead>
<tbody><tr><td>日期</td><td>date</td><td>是</td></tr><tr><td>金额</td><td>amount</td><td>是</td></tr><tr><td>分类</td><td>category</td><td>否</td></tr><tr><td>备注</td><td>note</td><td>否</td></tr></tbody></table>`,
  },
  'qa-report': {
    id: 'qa-report',
    name: 'R2-QA报告.pdf',
    type: 'pdf',
    meta: 'QA 验收报告',
    html: `<h1>R2-QA报告.pdf</h1><p>PDF 预览占位：API 78/78，UI 36/36，已知限制为仅内网地址。</p>`,
  },
}

export function findKnowledgeFile(id: string): KnowledgeFile | undefined {
  return knowledgeFiles[id]
}
