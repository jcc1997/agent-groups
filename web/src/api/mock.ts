import type { TodosSnapshot } from './types.ts'

// 待办 mock 只作为 GET /api/todos 的回退：旧 hub 返回 501、接口不可达或还没启动时，
// 页面用这份数据兜底并在顶部挂 MOCK 提示。rooms / agents 是真实接口，直聊页没有 mock 分支。
// 等最低支持版本不再出现 501 后，可以删掉 mockTodos 与页面上的 MOCK 提示。

function minutesAgo(minutes: number): string {
  return new Date(Date.now() - minutes * 60_000).toISOString()
}

export function mockTodos(): TodosSnapshot {
  return {
    pending: [
      {
        id: 'todo-meeting-1',
        kind: 'meeting',
        leaderName: '林曦',
        title: '需求澄清：待办应用的验收口径',
        createdAt: minutesAgo(64),
        status: 'pending',
        refId: 'room-meeting-1',
      },
      {
        id: 'todo-acceptance-1',
        kind: 'acceptance',
        leaderName: '阿达',
        title: '验收：待办应用 M1（3 个任务已完成）',
        createdAt: minutesAgo(38),
        status: 'pending',
        refId: 'room-acceptance-1',
      },
    ],
    completed: [
      {
        id: 'todo-approval-done-1',
        kind: 'approval',
        leaderName: '阿达',
        title: '申请在容器里执行 npm test',
        createdAt: minutesAgo(120),
        status: 'done',
        result: '已批准：容器内执行 npm test',
        resolvedAt: minutesAgo(96),
      },
      {
        id: 'todo-meeting-done-1',
        kind: 'meeting',
        leaderName: '木白',
        title: '接口对齐会议',
        createdAt: minutesAgo(1900),
        status: 'done',
        result: '会议结束：接口对齐',
        resolvedAt: minutesAgo(1800),
      },
    ],
  }
}
