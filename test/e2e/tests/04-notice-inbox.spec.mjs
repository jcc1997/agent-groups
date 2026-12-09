import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool } from '../helpers.mjs';

// E3: platform -> agent inbox. A decision creates an agent notice; it is
// readable via notice_list/notice_read and does not occupy room seq.
test('E3 notice inbox: decision creates a notice, read marks it delivered', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 通知' });

  const card = await mcpTool(hub, leader.token, 'room_say', {
    messages: [
      {
        kind: 'approval_request',
        text: '需要审批',
        data: { action: '修改工作区外文件', summary: 's', risk: 'r', options: ['允许', '拒绝'] },
      },
    ],
  });
  const cardId = card.messages[0].id;
  const before = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
  const beforeSeq = before.body.data.latestSeq;

  const decision = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'decision',
      data: { refMessageId: cardId, decision: 'approved', note: '可以' },
    }),
  });
  expect(decision.status).toBe(200);

  const list = await mcpTool(hub, leader.token, 'notice_list', { limit: 20 });
  const notice = (list.notices || []).find((n) => n.kind === 'approval.resolved');
  expect(notice, 'approval.resolved notice should exist').toBeTruthy();
  expect(notice.status).toBe('pending');

  const read = await mcpTool(hub, leader.token, 'notice_read', { noticeId: notice.id });
  expect(read.status).toBe('delivered');

  // notice does not occupy room seq: only the decision message was appended.
  const after = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
  expect(after.body.data.latestSeq).toBe(beforeSeq + 1);
});
