/**
 * ag-driver-host — Agent Groups DSH Host-only bundle（M1 链路 + M2 工具面）。
 *
 * 一个 Host 进程只服务一个平台 agent。插件做五件事：
 *   1. 注册系统提示词两个 section：平台底稿（order 0）与角色职责（order 1）；
 *      文案在 driver/prompts.js，M1 是占位版本，由 Lead 定稿。
 *   2. 注册平台工具（echo / room_say / room_read / thread_say / whoami /
 *      room_enter / requirement_* / task_* / worker_*，M4 的 repo_* /
 *      image_* / container_*，M5 的 meeting_* / acceptance_submit /
 *      notice_to_boss / approval_*，知识库 kb_* / memory_capture，任务指派
 *      task_assign，以及项目级boss意图记忆 boss_memory_*（leader 专用））：模型调用 → 插件把调用
 *      作为 `tool_call` 帧转发给 hub → 等 hub 的 `tool_result` → 把结果（或
 *      错误 message）交回模型。
 *   3. 主动连 hub 的 unix socket（JSONL，protocol 1），发 `hello`，等
 *      `hello_result {ok:true}`。
 *   4. 用 `ctx.agents.create()` 建会话；有 AG_SESSION_ID 时先
 *      `ctx.agents.resume()`，失败按配置降级为 create。拿到 handle 后发 `ready`。
 *   5. 收到 `ready_result {ok:true}` 后才写 `<agentDir>/ready.json`；
 *      driver/launch.ts 以这个文件作为「Host 已接上 hub」的信号。
 *
 * 另外支持 `deliver`（steer / followup）与 turn/status 事件上报，供 M1 直聊
 * 链路使用。插件只声明工具面并转发调用，参数校验与业务路由都在 hub 侧。
 *
 * 配置优先读 bundle row 的 `config`，其次读 launch.ts 注入的 `AG_*` 环境变量：
 *   AG_HUB_SOCKET / AG_AGENT_ID / AG_AGENT_TOKEN   必填
 *   AG_AGENT_DIR / AG_AGENT_NAME / AG_AGENT_ROLE   目录、显示名、leader|niuma
 *   AG_SESSION_ID                                   持久化会话 id（恢复用）
 *   AG_CWD / AG_PROVIDER / AG_MODEL / AG_DSH_HOME   会话参数
 *   AG_PLUGIN_LOG / AG_READY_FILE                   诊断日志与 ready 标记
 *   AG_PROMPT_BASE / AG_PROMPT_ROLE                 覆盖提示词文案（可选）
 *   AG_RECONNECT_MIN_MS / AG_RECONNECT_MAX_MS / AG_HELLO_TIMEOUT_MS /
 *   AG_READY_RETRY_MS / AG_TOOL_TIMEOUT_MS / AG_AGENT_RETRY_MS /
 *   AG_AGENT_RETRY_INITIAL_MS / AG_RESUME_FALLBACK / AG_PLUGIN_QUIET
 *
 * 本文件是纯 ESM，只 import Node 内置模块，不 import 任何 @deepseek-ai/* 包；
 * 这样 driver/test 可以用假 Host ctx 直接跑它，真 DSH 也能按 Host-only bundle
 * 加载（package.json 的 dsh.bundle.patch + cordis.patch.yml + index.js）。
 */
import crypto from 'node:crypto'
import fs from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import { PLATFORM_PROMPT, rolePrompt } from './prompts.js'

export const PLUGIN_NAME = 'ag-driver-host'
export const PROTOCOL = 1

/** Cordis 服务依赖：缺任意一个时插件保持 inactive，而不是让 Host 崩掉。 */
export const inject = ['agents', 'tools', 'systemPrompt']

const RESULT_SCHEMA = { type: 'object', additionalProperties: true }

const ECHO_TOOL = {
  name: 'echo',
  description:
    '把一段文本发给平台 hub 并原样返回，用于确认 agent 与 hub 的工具通道正常。只在需要验证通道时使用。',
  parameters: {
    type: 'object',
    properties: {
      text: { type: 'string', description: '要回传的文本。' },
      meta: {
        type: 'object',
        additionalProperties: true,
        description: '可选：原样回传给 hub 的附加字段。',
      },
    },
    required: ['text'],
    additionalProperties: false,
  },
}

const ROOM_SAY_TOOL = {
  name: 'room_say',
  description: '在房间里发言（适合公告和跨人协调；和某个 niuma 的跟进用线程会更清楚）。roomId 用投递信封里给的。',
  parameters: {
    type: 'object',
    properties: {
      roomId: { type: 'string', description: '房间 id；用投递信封里给的那个。' },
      text: { type: 'string', description: '要发到房间里的文本。' },
      mentions: {
        type: 'array',
        items: { type: 'string' },
        description: '可选：要 @ 的成员 id 列表。',
      },
    },
    required: ['roomId', 'text'],
    additionalProperties: false,
  },
}

const ROOM_READ_TOOL = {
  name: 'room_read',
  description: '读房间或线程消息；不传 threadRootId 读房间层，传了读该线程；limit 默认 10，最多 10',
  parameters: {
    type: 'object',
    properties: {
      roomId: { type: 'string', description: '房间 id；用投递信封里给的那个。' },
      afterSeq: { type: 'number', description: '可选：只读该序号之后的消息（不含 afterSeq）。' },
      limit: {
        type: 'number',
        description: '可选：本次最多读多少条；默认 10，最多 10。',
        default: 10,
        minimum: 1,
        maximum: 10,
      },
      threadRootId: { type: 'string', description: '可选：线程根消息 id；传了就读线程层。' },
    },
    required: ['roomId'],
    additionalProperties: false,
  },
}

const THREAD_SAY_TOOL = {
  name: 'thread_say',
  description: '在线程里发言；适合 leader 与 niuma 的派活、设计评审和进度跟进。rootMessageId 用投递信封给的，或先用 room_say 发根消息再取 messageId。',
  parameters: {
    type: 'object',
    properties: {
      rootMessageId: { type: 'string', description: '线程的根消息 id；用投递信封里给的那个。' },
      text: { type: 'string', description: '要发到线程里的文本。' },
      mentions: {
        type: 'array',
        items: { type: 'string' },
        description: '可选：要 @ 的成员 id 列表。',
      },
    },
    required: ['rootMessageId', 'text'],
    additionalProperties: false,
  },
}

const WHOAMI_TOOL = {
  name: 'whoami',
  description: '我是谁：agentId、角色、所在房间',
  parameters: {
    type: 'object',
    properties: {},
    required: [],
    additionalProperties: false,
  },
}

const ROOM_ENTER_TOOL = {
  name: 'room_enter',
  description: '进入/切换到某个房间',
  parameters: {
    type: 'object',
    properties: {
      roomId: { type: 'string', description: '要进入或切换到的房间 id。' },
    },
    required: ['roomId'],
    additionalProperties: false,
  },
}

const REQUIREMENT_READ_TOOL = {
  name: 'requirement_read',
  description: '读需求；不传 id 时返回我负责的需求',
  parameters: {
    type: 'object',
    properties: {
      id: { type: 'string', description: '可选：需求 id；不传时返回我负责的需求。' },
    },
    required: [],
    additionalProperties: false,
  },
}

const REQUIREMENT_CREATE_TOOL = {
  name: 'requirement_create',
  description: '创建需求（leader 用）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '需求所属项目 id。' },
      title: { type: 'string', description: '需求标题。' },
      description: { type: 'string', description: '可选：需求描述。' },
      goal: { type: 'string', description: '可选：需求目标。' },
      acceptance: { type: 'string', description: '可选：验收标准。' },
      constraints: { type: 'string', description: '可选：约束条件。' },
    },
    required: ['projectId', 'title'],
    additionalProperties: false,
  },
}

const TASK_CREATE_TOOL = {
  name: 'task_create',
  description: '在需求下创建任务（leader 用）',
  parameters: {
    type: 'object',
    properties: {
      requirementId: { type: 'string', description: '任务所属需求 id。' },
      title: { type: 'string', description: '任务标题。' },
      description: { type: 'string', description: '可选：任务描述。' },
      assignee: { type: 'string', description: '可选：负责人 agent id。' },
    },
    required: ['requirementId', 'title'],
    additionalProperties: false,
  },
}

const TASK_READ_TOOL = {
  name: 'task_read',
  description: '列出需求下的任务',
  parameters: {
    type: 'object',
    properties: {
      requirementId: { type: 'string', description: '要列任务的需求 id。' },
    },
    required: ['requirementId'],
    additionalProperties: false,
  },
}

const TASK_STATUS_TOOL = {
  name: 'task_status',
  description: '更新任务状态（niuma 只能改自己的）',
  parameters: {
    type: 'object',
    properties: {
      id: { type: 'string', description: '任务 id。' },
      status: {
        type: 'string',
        enum: ['todo', 'in_progress', 'done', 'parked'],
        description: '目标状态：todo / in_progress / done / parked。',
      },
    },
    required: ['id', 'status'],
    additionalProperties: false,
  },
}

const TASK_NOTE_TOOL = {
  name: 'task_note',
  description: '给任务追加进度备注',
  parameters: {
    type: 'object',
    properties: {
      id: { type: 'string', description: '任务 id。' },
      text: { type: 'string', description: '要追加的进度备注。' },
    },
    required: ['id', 'text'],
    additionalProperties: false,
  },
}

const TASK_ASSIGN_TOOL = {
  name: 'task_assign',
  description: '把任务指派给下属；agentId 为空表示取消指派',
  parameters: {
    type: 'object',
    properties: {
      taskId: { type: 'string', description: '要指派的任务 id。' },
      agentId: { type: 'string', description: '可选：接手的下属 agentId；传空表示取消指派。' },
    },
    required: ['taskId'],
    additionalProperties: false,
  },
}

// ---- 方向变更：boss中途改方向后，先改需求口径、再重排任务 ------------------

const REQUIREMENT_UPDATE_TOOL = {
  name: 'requirement_update',
  description:
    '改需求口径（leader 用）：boss中途改方向时更新目标与验收标准，再按新口径重排任务；同一目标的变化不要另开需求',
  parameters: {
    type: 'object',
    properties: {
      id: { type: 'string', description: '要改的需求 id。' },
      title: { type: 'string', description: '可选：新的需求标题；不传则保持原样。' },
      description: { type: 'string', description: '可选：新的需求描述；不传则保持原样。' },
      goal: { type: 'string', description: '可选：新的需求目标；不传则保持原样。' },
      acceptance: { type: 'string', description: '可选：新的验收标准（验收口径）；不传则保持原样。' },
      constraints: { type: 'string', description: '可选：新的约束条件；不传则保持原样。' },
    },
    required: ['id'],
    additionalProperties: false,
  },
}

const TASK_UPDATE_TOOL = {
  name: 'task_update',
  description: '改任务标题或描述（leader 用）：需求方向变更后用它重排已有任务，不必删了重建',
  parameters: {
    type: 'object',
    properties: {
      taskId: { type: 'string', description: '要改的任务 id。' },
      title: { type: 'string', description: '可选：新的任务标题；不传则保持原样。' },
      description: { type: 'string', description: '可选：新的任务描述；不传则保持原样。' },
    },
    required: ['taskId'],
    additionalProperties: false,
  },
}

const WORKER_SPAWN_TOOL = {
  name: 'worker_spawn',
  description: '创建一个下属 niuma（leader 用）。name 可省略，平台会给英文代号。',
  parameters: {
    type: 'object',
    properties: {
      name: { type: 'string', description: '可选：下属名字；省略时平台自动生成英文代号。' },
      taskId: { type: 'string', description: '可选：让新下属直接负责的任务 id。' },
    },
    required: [],
    additionalProperties: false,
  },
}

const WORKER_LIST_TOOL = {
  name: 'worker_list',
  description: '列出我的下属',
  parameters: {
    type: 'object',
    properties: {},
    required: [],
    additionalProperties: false,
  },
}

// ---- M4：仓库只读与合并（leader） -----------------------------------------

const REPO_TREE_TOOL = {
  name: 'repo_tree',
  description: '看仓库目录树（leader）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      path: { type: 'string', description: '可选：目录路径（仓库相对路径）；默认看根目录。' },
      depth: {
        type: 'number',
        description: '可选：往下展开几层；默认 2，范围 1–20。',
        minimum: 1,
        maximum: 20,
      },
    },
    required: ['projectId'],
    additionalProperties: false,
  },
}

const REPO_READ_TOOL = {
  name: 'repo_read',
  description: '读仓库文件（leader）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      path: { type: 'string', description: '文件路径（仓库相对路径）。' },
      startLine: { type: 'number', description: '可选：起始行（从 1 开始）。', minimum: 1 },
      endLine: { type: 'number', description: '可选：结束行（含）。', minimum: 1 },
    },
    required: ['projectId', 'path'],
    additionalProperties: false,
  },
}

const REPO_SEARCH_TOOL = {
  name: 'repo_search',
  description: '在仓库里搜索（leader）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      query: { type: 'string', description: '要搜索的文本（默认按字面量匹配）。' },
      glob: { type: 'string', description: '可选：paths 过滤，例如 *.ts 或 src/**。' },
      limit: {
        type: 'number',
        description: '可选：最多返回多少条；默认 20，最多 200。',
        minimum: 1,
        maximum: 200,
      },
    },
    required: ['projectId', 'query'],
    additionalProperties: false,
  },
}

const REPO_DIFF_TOOL = {
  name: 'repo_diff',
  description: '看两个 ref 的 diff（leader）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      base: { type: 'string', description: '基线 ref（分支或提交）。' },
      head: { type: 'string', description: '对比 ref（分支或提交）。' },
    },
    required: ['projectId', 'base', 'head'],
    additionalProperties: false,
  },
}

const REPO_LOG_TOOL = {
  name: 'repo_log',
  description: '看提交历史（leader）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      branch: { type: 'string', description: '可选：分支或 ref；默认 HEAD。' },
      limit: {
        type: 'number',
        description: '可选：最多返回多少条提交；默认 20，最多 200。',
        minimum: 1,
        maximum: 200,
      },
    },
    required: ['projectId'],
    additionalProperties: false,
  },
}

const REPO_MERGE_TOOL = {
  name: 'repo_merge',
  description: '合并分支（leader）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      from: { type: 'string', description: '来源分支或 ref。' },
      into: { type: 'string', description: '接收合并的目标本地分支。' },
      message: { type: 'string', description: '可选：合并提交信息。' },
    },
    required: ['projectId', 'from', 'into'],
    additionalProperties: false,
  },
}

// ---- M4：容器服务 ----------------------------------------------------------

const IMAGE_BUILD_TOOL = {
  name: 'image_build',
  description: '构建项目镜像',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      tag: { type: 'string', description: '镜像 tag（构建产物名）。' },
      dockerfile: {
        type: 'string',
        description: '可选：Dockerfile 路径（仓库相对路径）；不传时按约定自动探测。',
      },
      context: { type: 'string', description: '可选：构建上下文目录（仓库相对路径）。' },
      ref: { type: 'string', description: '可选：构建所用的 git ref；默认 HEAD。' },
    },
    required: ['projectId', 'tag'],
    additionalProperties: false,
  },
}

const IMAGE_LIST_TOOL = {
  name: 'image_list',
  description: '列出项目镜像',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
    },
    required: ['projectId'],
    additionalProperties: false,
  },
}

const CONTAINER_CREATE_TOOL = {
  name: 'container_create',
  description: '创建并启动容器',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      image: { type: 'string', description: '可选：镜像；不传时用项目默认镜像。' },
      mode: {
        type: 'string',
        enum: ['mount', 'clone'],
        description: 'mount 直接挂载仓库，clone 在容器内克隆指定 ref。',
      },
      mounts: {
        type: 'array',
        description: '可选：mount 模式的挂载列表。',
        items: {
          type: 'object',
          properties: {
            source: { type: 'string', description: '宿主机路径。' },
            target: { type: 'string', description: '容器内绝对路径。' },
          },
          required: ['source', 'target'],
          additionalProperties: false,
        },
      },
      ref: { type: 'string', description: '可选：clone 模式的 git ref。' },
      env: {
        type: 'object',
        additionalProperties: { type: 'string' },
        description: '可选：环境变量键值对。',
      },
      ports: {
        type: 'array',
        description: '可选：端口映射；元素可以是容器端口数字，或 {containerPort, hostPort} 对象。',
        items: {
          anyOf: [
            { type: 'number' },
            {
              type: 'object',
              properties: {
                containerPort: { type: 'number', description: '容器端口。' },
                hostPort: { type: 'number', description: '可选：宿主机端口。' },
              },
              required: ['containerPort'],
              additionalProperties: false,
            },
          ],
        },
      },
      cpus: { type: 'number', description: '可选：CPU 核数上限。', minimum: 0 },
      memory: { type: 'string', description: '可选：内存上限，如 512m / 2g。' },
      workdir: { type: 'string', description: '可选：容器内工作目录。' },
      start: { type: 'boolean', description: '可选：创建后是否立即启动；默认 true。', default: true },
    },
    required: ['projectId', 'mode'],
    additionalProperties: false,
  },
}

const CONTAINER_EXEC_TOOL = {
  name: 'container_exec',
  description: '在容器里执行命令',
  parameters: {
    type: 'object',
    properties: {
      containerId: { type: 'string', description: '容器 id。' },
      command: { type: 'string', description: '要在容器里执行的命令。' },
      timeoutMs: {
        type: 'number',
        description: '可选：执行超时毫秒数；默认 60000。',
        minimum: 1,
      },
    },
    required: ['containerId', 'command'],
    additionalProperties: false,
  },
}

const CONTAINER_LOGS_TOOL = {
  name: 'container_logs',
  description: '看容器日志',
  parameters: {
    type: 'object',
    properties: {
      containerId: { type: 'string', description: '容器 id。' },
      tail: {
        type: 'number',
        description: '可选：最多看最后多少行；默认 100。',
        minimum: 1,
      },
    },
    required: ['containerId'],
    additionalProperties: false,
  },
}

const CONTAINER_LIST_TOOL = {
  name: 'container_list',
  description: '列出容器',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '可选：只列该项目的容器。' },
    },
    required: [],
    additionalProperties: false,
  },
}

const CONTAINER_START_TOOL = {
  name: 'container_start',
  description: '启动容器',
  parameters: {
    type: 'object',
    properties: {
      containerId: { type: 'string', description: '容器 id。' },
    },
    required: ['containerId'],
    additionalProperties: false,
  },
}

const CONTAINER_STOP_TOOL = {
  name: 'container_stop',
  description: '停止容器',
  parameters: {
    type: 'object',
    properties: {
      containerId: { type: 'string', description: '容器 id。' },
    },
    required: ['containerId'],
    additionalProperties: false,
  },
}

const CONTAINER_REMOVE_TOOL = {
  name: 'container_remove',
  description: '删除容器',
  parameters: {
    type: 'object',
    properties: {
      containerId: { type: 'string', description: '容器 id。' },
    },
    required: ['containerId'],
    additionalProperties: false,
  },
}

// ---- M5：boss 待办三类（会议 / 审批 / 验收）+ 知会（直聊，不占待办） --------

const MEETING_REQUEST_TOOL = {
  name: 'meeting_request',
  description: '发起会议，邀请boss与指定下属',
  parameters: {
    type: 'object',
    properties: {
      title: { type: 'string', description: '会议标题。' },
      inviteAgentIds: {
        type: 'array',
        items: { type: 'string' },
        description: '可选：要邀请的下属 agent id 列表；boss会自动入会。',
      },
    },
    required: ['title'],
    additionalProperties: false,
  },
}

const MEETING_CLOSE_TOOL = {
  name: 'meeting_close',
  description: '收尾并关闭当前会议',
  parameters: {
    type: 'object',
    properties: {
      meetingId: { type: 'string', description: '可选：要关闭的会议 id；不传时关当前未完成的那场。' },
    },
    required: [],
    additionalProperties: false,
  },
}

const ACCEPTANCE_SUBMIT_TOOL = {
  name: 'acceptance_submit',
  description: '提交验收，创建验收房间与验收卡',
  parameters: {
    type: 'object',
    properties: {
      requirementId: { type: 'string', description: '要验收的需求 id。' },
      summary: { type: 'string', description: '验收摘要：做了什么、怎么验证。' },
      branch: { type: 'string', description: '交付分支名。' },
      evidence: {
        type: 'array',
        items: { type: 'string' },
        description: '可选：证据列表，例如测试输出、日志片段或文件路径。',
      },
    },
    required: ['requirementId', 'summary', 'branch'],
    additionalProperties: false,
  },
}

const NOTICE_TO_BOSS_TOOL = {
  name: 'notice_to_boss',
  description: '给boss发知会，直接发到与boss的直聊房间，不占待办',
  parameters: {
    type: 'object',
    properties: {
      title: { type: 'string', description: '知会标题（直聊消息的首行）。' },
      text: { type: 'string', description: '可选：知会正文。' },
    },
    required: ['title'],
    additionalProperties: false,
  },
}

const APPROVAL_REQUEST_TOOL = {
  name: 'approval_request',
  description: '发起审批请求：niuma 发给 leader，leader 发给boss',
  parameters: {
    type: 'object',
    properties: {
      kind: { type: 'string', description: '审批类型，例如 merge / release / decision。' },
      payload: {
        type: 'object',
        additionalProperties: true,
        description: '可选：审批内容，原样交给审批人。',
      },
    },
    required: ['kind'],
    additionalProperties: false,
  },
}

const APPROVAL_DECIDE_TOOL = {
  name: 'approval_decide',
  description: '处理下属的审批请求',
  parameters: {
    type: 'object',
    properties: {
      approvalId: { type: 'string', description: '审批 id。' },
      decision: {
        type: 'string',
        enum: ['approved', 'rejected'],
        description: '决定：approved 通过 / rejected 驳回。',
      },
    },
    required: ['approvalId', 'decision'],
    additionalProperties: false,
  },
}

// ---- 知识库（项目级：读走 kb_*，写走 memory_capture，leader 专用） ---------

const KB_INDEX_TOOL = {
  name: 'kb_index',
  description: '列出项目知识库条目',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
    },
    required: ['projectId'],
    additionalProperties: false,
  },
}

const KB_READ_TOOL = {
  name: 'kb_read',
  description: '读一条知识（range 形如 "24-60"）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      id: { type: 'string', description: '知识条目 id（用 kb_index / kb_search 拿到的）。' },
      range: { type: 'string', description: '可选：行范围，形如 "24-60"；单次最多 200 行。' },
    },
    required: ['projectId', 'id'],
    additionalProperties: false,
  },
}

const KB_SEARCH_TOOL = {
  name: 'kb_search',
  description: '搜索项目知识库',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      query: { type: 'string', description: '要搜索的关键词。' },
      limit: {
        type: 'number',
        description: '可选：最多返回多少条；默认 8，最多 20。',
        minimum: 1,
        maximum: 20,
      },
      kind: {
        type: 'string',
        description: '可选：只搜某一类记忆/知识，例如 decision / fact / constraint。',
      },
    },
    required: ['projectId', 'query'],
    additionalProperties: false,
  },
}

const KB_CONTEXT_TOOL = {
  name: 'kb_context',
  description: '取当前任务的注入包',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      requirementId: { type: 'string', description: '可选：需求 id；不传时只给项目级内容。' },
    },
    required: ['projectId'],
    additionalProperties: false,
  },
}

const MEMORY_CAPTURE_TOOL = {
  name: 'memory_capture',
  description: '写一条项目记忆（leader 专用）',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '项目 id。' },
      text: { type: 'string', description: '要记的结论 / 事实 / 约束，建议不超过 2 行。' },
      kind: {
        type: 'string',
        enum: ['decision', 'fact', 'constraint', 'preference', 'question', 'handoff'],
        description: '记忆类型：decision / fact / constraint / preference / question / handoff。',
      },
      scope: { type: 'string', description: '作用域：project、req-xx 或 task:xx。' },
      refs: {
        type: 'array',
        items: { type: 'string' },
        description: '可选：关联对象 id 列表（会议、需求、任务等）。',
      },
      supersedes: { type: 'string', description: '可选：被本条作废的旧记忆 id。' },
    },
    required: ['projectId', 'text', 'kind', 'scope'],
    additionalProperties: false,
  },
}

// ---- boss意图记忆（项目级：只有 leader 能读写，niuma 调用会被 hub 拒绝） ----

const BOSS_MEMORY_READ_TOOL = {
  name: 'boss_memory_read',
  description: '读boss意图记忆（leader 专用）：boss的偏好、目标、确认与否决；说话前先读一遍',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '可选：项目 id；不传时按当前项目推断。' },
    },
    required: [],
    additionalProperties: false,
  },
}

const BOSS_MEMORY_ADD_TOOL = {
  name: 'boss_memory_add',
  description:
    '写一条boss意图记忆（leader 专用）：记下boss新表达的偏好、目标、确认与否决；category 是自由字符串，不是枚举，按语义自取',
  parameters: {
    type: 'object',
    properties: {
      projectId: { type: 'string', description: '可选：项目 id；不传时按当前项目推断。' },
      category: {
        type: 'string',
        description: '记忆分类：自由字符串，不是枚举；按语义自取，例如 目标 / 偏好 / 否决。',
      },
      text: { type: 'string', description: 'boss的原意或结论，一句话写清，别替换成立场。' },
      source: { type: 'string', description: '可选：出处，例如消息 / 会议 / 需求的 id。' },
    },
    required: ['category', 'text'],
    additionalProperties: false,
  },
}

const BOSS_MEMORY_UPDATE_TOOL = {
  name: 'boss_memory_update',
  description:
    '改或删一条boss意图记忆（leader 专用）：boss改口、纠正或作废旧意图时用；category 是自由字符串，不是枚举',
  parameters: {
    type: 'object',
    properties: {
      id: { type: 'string', description: '要改的记忆 id（boss_memory_read 返回的）。' },
      category: { type: 'string', description: '可选：新分类，自由字符串，不是枚举。' },
      text: { type: 'string', description: '可选：新内容，整条替换旧文本。' },
      delete: {
        type: 'boolean',
        description: '可选：true 表示删掉这条记忆；与 category / text 同时给时按删除处理。',
      },
    },
    required: ['id'],
    additionalProperties: false,
  },
}

// ---- 通知（所有 agent：notice 只读自己的） ----------------------------------

const NOTICE_LIST_TOOL = {
  name: 'notice_list',
  description: '列平台发给我的通知：默认全部，可用 status 只看未投递或已投递的',
  parameters: {
    type: 'object',
    properties: {
      status: {
        type: 'string',
        enum: ['pending', 'delivered'],
        description: '可选：只看某种状态，pending 是还没投递的，delivered 是已投递的。',
      },
      limit: {
        type: 'number',
        description: '可选：最多返回多少条；不传返回全部，最多 500。',
        minimum: 1,
        maximum: 500,
      },
    },
    required: [],
    additionalProperties: false,
  },
}

const NOTICE_READ_TOOL = {
  name: 'notice_read',
  description: '读一条通知；读后平台会把它从 pending 标成 delivered',
  parameters: {
    type: 'object',
    properties: {
      id: { type: 'string', description: '通知 id（notice_list 返回的）。' },
    },
    required: ['id'],
    additionalProperties: false,
  },
}

/**
 * 工具注册顺序 = 模型看到的工具面顺序，也是 TOOL_NAMES 的来源。
 * 新增工具只改这里和上面的定义，注册循环与清单自动保持一致。
 */
export const PLATFORM_TOOLS = [
  ECHO_TOOL,
  ROOM_SAY_TOOL,
  ROOM_READ_TOOL,
  THREAD_SAY_TOOL,
  WHOAMI_TOOL,
  ROOM_ENTER_TOOL,
  REQUIREMENT_READ_TOOL,
  REQUIREMENT_CREATE_TOOL,
  TASK_CREATE_TOOL,
  TASK_READ_TOOL,
  TASK_STATUS_TOOL,
  TASK_NOTE_TOOL,
  WORKER_SPAWN_TOOL,
  WORKER_LIST_TOOL,
  REPO_TREE_TOOL,
  REPO_READ_TOOL,
  REPO_SEARCH_TOOL,
  REPO_DIFF_TOOL,
  REPO_LOG_TOOL,
  REPO_MERGE_TOOL,
  IMAGE_BUILD_TOOL,
  IMAGE_LIST_TOOL,
  CONTAINER_CREATE_TOOL,
  CONTAINER_EXEC_TOOL,
  CONTAINER_LOGS_TOOL,
  CONTAINER_LIST_TOOL,
  CONTAINER_START_TOOL,
  CONTAINER_STOP_TOOL,
  CONTAINER_REMOVE_TOOL,
  MEETING_REQUEST_TOOL,
  MEETING_CLOSE_TOOL,
  ACCEPTANCE_SUBMIT_TOOL,
  NOTICE_TO_BOSS_TOOL,
  APPROVAL_REQUEST_TOOL,
  APPROVAL_DECIDE_TOOL,
  KB_INDEX_TOOL,
  KB_READ_TOOL,
  KB_SEARCH_TOOL,
  KB_CONTEXT_TOOL,
  MEMORY_CAPTURE_TOOL,
  TASK_ASSIGN_TOOL,
  REQUIREMENT_UPDATE_TOOL,
  TASK_UPDATE_TOOL,
  BOSS_MEMORY_READ_TOOL,
  BOSS_MEMORY_ADD_TOOL,
  BOSS_MEMORY_UPDATE_TOOL,
  NOTICE_LIST_TOOL,
  NOTICE_READ_TOOL,
]

export const TOOL_NAMES = PLATFORM_TOOLS.map((tool) => tool.name)

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

function positiveInt(value, fallback) {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : fallback
}

/** 把未知异常收敛成 `{code, message}`，日志与工具错误都用它。 */
export function describeError(error, fallbackCode = 'ERROR') {
  const shape = { code: fallbackCode, message: '未知错误' }
  if (error === null || error === undefined) return shape
  if (typeof error === 'object') {
    const name = typeof error.name === 'string' ? error.name : ''
    if (typeof error.code === 'string' && error.code) shape.code = error.code
    else if (name && name !== 'Error') shape.code = name
    if (typeof error.message === 'string' && error.message) shape.message = error.message
    if (name) shape.name = name
    if (typeof error.hint === 'string' && error.hint) shape.hint = error.hint
  } else {
    shape.message = String(error)
  }
  return shape
}

function makeSessionId(agentId) {
  const safe =
    String(agentId || 'agent')
      .replace(/[^A-Za-z0-9_-]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 40) || 'agent'
  return `ag-${safe}-${Date.now().toString(36)}-${crypto.randomUUID().slice(0, 6)}`
}

function normalizeToolResult(tool, value) {
  if (value !== null && typeof value === 'object' && !Array.isArray(value)) return value
  return { ok: true, result: value, note: `${tool}: hub 返回了非对象结果，已包成 .result` }
}

function renderResultText(value) {
  let text
  try {
    text = JSON.stringify(value, null, 2)
  } catch {
    text = String(value)
  }
  if (text === undefined) text = String(value)
  const limit = 20000
  if (text.length > limit) return `${text.slice(0, limit)}\n…<已截断 ${text.length - limit} 字符>`
  return text
}

function formatHubToolError(tool, error) {
  const shape = error && typeof error === 'object' ? error : {}
  const code = typeof shape.code === 'string' && shape.code ? shape.code : 'HUB_TOOL_ERROR'
  const message =
    typeof shape.message === 'string' && shape.message ? shape.message : `平台拒绝了 ${tool}，但没有给出原因。`
  const hint = typeof shape.hint === 'string' && shape.hint ? `（提示：${shape.hint}）` : ''
  const retryable = shape.retryable === true ? '（可重试）' : shape.retryable === false ? '（不可重试）' : ''
  return `[${code}] ${message}${hint}${retryable}`
}

function makeAbortError() {
  const error = new Error('tool call aborted')
  error.name = 'AbortError'
  return error
}

/**
 * 读配置：bundle row config 优先，其次 AG_* 环境变量。
 * 测试可以直接传 config，绕过环境变量。
 */
export function readSettings(config = {}) {
  const env = process.env
  const agentDir = path.resolve(
    config.agentDir || env.AG_AGENT_DIR || path.join(env.DSH_HOME || process.cwd(), 'agents', 'agent'),
  )
  return {
    agentDir,
    hubSocket: config.hubSocket || env.AG_HUB_SOCKET || '',
    agentId: config.agentId || env.AG_AGENT_ID || '',
    agentName: config.agentName || env.AG_AGENT_NAME || '',
    role: config.role || env.AG_AGENT_ROLE || 'niuma',
    token: config.token || env.AG_AGENT_TOKEN || '',
    sessionId: config.sessionId || env.AG_SESSION_ID || '',
    cwd: path.resolve(config.cwd || env.AG_CWD || path.join(agentDir, 'work')),
    provider: config.provider || env.AG_PROVIDER || '',
    model: config.model || env.AG_MODEL || '',
    logFile: config.logFile || env.AG_PLUGIN_LOG || path.join(agentDir, 'plugin.jsonl'),
    readyFile: config.readyFile || env.AG_READY_FILE || path.join(agentDir, 'ready.json'),
    promptBase: config.promptBase || env.AG_PROMPT_BASE || '',
    promptRole: config.promptRole || env.AG_PROMPT_ROLE || '',
    quiet: Boolean(config.quiet) || env.AG_PLUGIN_QUIET === '1',
    reconnectMinMs: positiveInt(config.reconnectMinMs ?? env.AG_RECONNECT_MIN_MS, 200),
    reconnectMaxMs: positiveInt(config.reconnectMaxMs ?? env.AG_RECONNECT_MAX_MS, 5000),
    helloTimeoutMs: positiveInt(config.helloTimeoutMs ?? env.AG_HELLO_TIMEOUT_MS, 10000),
    readyRetryMs: positiveInt(config.readyRetryMs ?? env.AG_READY_RETRY_MS, 2000),
    toolTimeoutMs: positiveInt(config.toolTimeoutMs ?? env.AG_TOOL_TIMEOUT_MS, 120000),
    agentRetryMs: positiveInt(config.agentRetryMs ?? env.AG_AGENT_RETRY_MS, 3000),
    agentRetryInitialMs: positiveInt(config.agentRetryInitialMs ?? env.AG_AGENT_RETRY_INITIAL_MS, 100),
    maxQueuedEvents: positiveInt(config.maxQueuedEvents, 500),
    resumeFallback:
      config.resumeFallback === undefined ? env.AG_RESUME_FALLBACK !== '0' : config.resumeFallback !== false,
    dshHome: env.DSH_HOME || null,
  }
}

// ---------------------------------------------------------------------------
// 插件入口
// ---------------------------------------------------------------------------

/** 读取单个 skill 的正文（去掉 frontmatter）。 */
function readSkillBody(agentDir, name) {
  const file = path.join(agentDir, '.agents', 'skills', name, 'SKILL.md')
  if (!fs.existsSync(file)) return ''
  const text = fs.readFileSync(file, 'utf8')
  return text.replace(/^---\n[\s\S]*?\n---\n?/, '').trim()
}

/**
 * Cordis Host 插件入口。
 * @param {object} ctx Host context，需要 agents / tools / systemPrompt / on / effect
 * @param {object} [config] bundle row config；缺省字段回落到 AG_* 环境变量
 */
/** 读取 agent 目录下 .agents/skills 中的 SKILL.md，生成给模型看的「可用 skill」目录。 */
function skillCatalog(agentDir) {
  const root = path.join(agentDir, '.agents', 'skills')
  if (!fs.existsSync(root)) return ''
  const lines = []
  for (const entry of fs.readdirSync(root, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue
    const file = path.join(root, entry.name, 'SKILL.md')
    if (!fs.existsSync(file)) continue
    let text = ''
    try { text = fs.readFileSync(file, 'utf8') } catch { continue }
    const fm = text.match(/^---\n([\s\S]*?)\n---/)
    const front = fm ? fm[1] : ''
    const name = (front.match(/^name:\s*(.+)$/m)?.[1] ?? entry.name).trim()
    const description = (front.match(/^description:\s*(.+)$/m)?.[1] ?? '').trim()
    lines.push(`- ${name}${description ? `：${description}` : ''}（需要时用 skill 工具加载全文，不要凭印象照做）`)
  }
  if (lines.length === 0) return ''
  return `可用 skill：\n${lines.join('\n')}\n\n在对应场景先加载 skill 再行动；没有对应 skill 时说明缺什么。`
}

export function apply(ctx, config = {}) {
  const settings = readSettings(config)

  fs.mkdirSync(settings.agentDir, { recursive: true, mode: 0o700 })
  try {
    fs.chmodSync(settings.agentDir, 0o700)
  } catch {
    /* 有些文件系统不支持 chmod */
  }
  try {
    fs.mkdirSync(path.dirname(settings.logFile), { recursive: true, mode: 0o700 })
    if (!fs.existsSync(settings.logFile)) fs.writeFileSync(settings.logFile, '', { mode: 0o600 })
  } catch {
    /* 日志失败不能影响插件 */
  }

  const log = (record) => {
    try {
      fs.appendFileSync(
        settings.logFile,
        `${JSON.stringify({
          ts: Date.now(),
          iso: new Date().toISOString(),
          pid: process.pid,
          plugin: PLUGIN_NAME,
          ...record,
        })}\n`,
      )
    } catch {
      /* 日志失败不能影响插件 */
    }
  }
  const say = (line) => {
    if (!settings.quiet) console.log(`[${PLUGIN_NAME}] ${line}`)
    log({ kind: 'console', line })
  }

  const missing = []
  if (!settings.hubSocket) missing.push('AG_HUB_SOCKET')
  if (!settings.agentId) missing.push('AG_AGENT_ID')
  if (!settings.token) missing.push('AG_AGENT_TOKEN')
  if (missing.length > 0) {
    log({ kind: 'plugin/inactive', missing })
    say(`inactive: missing ${missing.join(', ')} — this Host is not attached to a hub`)
    return
  }

  // 上一次 Host 留下的 ready 标记绝不能骗过本次 launch。
  fs.rmSync(settings.readyFile, { force: true })

  let disposed = false
  let toolCallSeq = 0
  let messageSeq = 0
  const pendingTools = new Map()
  const outbox = []
  let outboxDropped = 0
  const disposers = []
  let acquireTimer = null

  const runtime = {
    agent: null,
    handle: null,
    sessionId: '',
    resumed: false,
    recovery: null,
    ready: false,
    status: null,
    acquiring: false,
    bootAttempts: 0,
    resumeAttempts: 0,
  }

  const conn = {
    socket: null,
    connected: false,
    helloAcked: false,
    readySent: false,
    buffer: '',
    backoffMs: settings.reconnectMinMs,
    reconnectTimer: null,
    readyRetryTimer: null,
    helloTimer: null,
  }

  // ---- 系统提示词：平台底稿 + 角色职责 ------------------------------------
  const sections = [
    { name: 'ag:platform', order: 0, text: settings.promptBase || PLATFORM_PROMPT },
    { name: 'ag:role', order: 1, text: settings.promptRole || rolePrompt(settings.role) },
  ]
  const roleSkills = settings.role === 'leader'
    ? ['platform-model', 'boss-alignment', 'team-delivery', 'git-workflow', 'requirement-design', 'team-roles', 'review-practice']
    : settings.role === 'niuma' ? ['platform-model', 'task-execution', 'git-workflow', 'requirement-design', 'team-roles', 'review-practice'] : []
  if (roleSkills.length > 0) {
    // 角色 skill 一启动就注入，保证真的按规则行动；文件仍是可编辑来源。
    for (const [index, name] of roleSkills.entries()) {
      const body = readSkillBody(settings.agentDir, name)
      if (body) sections.push({ name: `ag:skill:${name}`, order: 3 + index, text: `## ${name}\n\n${body}` })
    }
  } else {
    sections.push({ name: 'ag:skills', order: 2, text: skillCatalog(settings.agentDir) })
  }
  for (const section of sections) {
    if (!section.text) continue
    try {
      const dispose = ctx.systemPrompt.section({ ...section, interpolate: false })
      if (typeof dispose === 'function') disposers.push(dispose)
      log({ kind: 'prompt/section-registered', name: section.name, order: section.order, bytes: Buffer.byteLength(section.text) })
    } catch (error) {
      log({ kind: 'prompt/section-failed', name: section.name, error: describeError(error) })
      say(`failed to register prompt section ${section.name}: ${describeError(error).message}`)
    }
  }

  // ---- 通道基础 ------------------------------------------------------------
  const canSend = () => conn.connected && conn.helloAcked

  const sendFrame = (frame) => {
    if (disposed) return false
    if (!conn.socket || !conn.connected) return false
    try {
      conn.socket.write(`${JSON.stringify(frame)}\n`)
      return true
    } catch (error) {
      log({ kind: 'hub/write-error', type: frame && frame.type, error: describeError(error) })
      return false
    }
  }

  const sendOrQueue = (frame) => {
    if (canSend() && sendFrame(frame)) return true
    if (outbox.length >= settings.maxQueuedEvents) {
      outbox.shift()
      outboxDropped += 1
    }
    outbox.push(frame)
    return false
  }

  const flushOutbox = () => {
    if (!canSend() || outbox.length === 0) return
    const pending = outbox.splice(0, outbox.length)
    for (const frame of pending) sendFrame(frame)
    if (outboxDropped > 0) {
      log({ kind: 'event/dropped', count: outboxDropped })
      outboxDropped = 0
    }
  }

  const failPendingTools = (code, message) => {
    for (const [requestId, entry] of [...pendingTools.entries()]) {
      pendingTools.delete(requestId)
      try {
        entry.reject(new Error(`[${code}] ${message}`))
      } catch {
        /* ignore */
      }
    }
  }

  // ---- ready 标记 ----------------------------------------------------------
  const writeReadyFile = () => {
    const record = {
      protocol: PROTOCOL,
      plugin: PLUGIN_NAME,
      agentId: settings.agentId,
      agentName: settings.agentName || undefined,
      role: settings.role,
      sessionId: runtime.sessionId,
      resumed: runtime.resumed,
      recovery: runtime.recovery || undefined,
      pid: process.pid,
      hubSocket: settings.hubSocket,
      agentDir: settings.agentDir,
      dshHome: settings.dshHome || undefined,
      cwd: settings.cwd,
      ts: Date.now(),
    }
    // 保留 launcher 可能合并进来的 web 字段（M1 用不到，但别丢）。
    try {
      const previous = JSON.parse(fs.readFileSync(settings.readyFile, 'utf8'))
      if (previous && previous.webUrl) {
        record.web = true
        record.webUrl = previous.webUrl
        record.webPort = previous.webPort
        record.webToken = previous.webToken
      }
    } catch {
      /* 没有旧标记 */
    }
    try {
      const tmp = `${settings.readyFile}.tmp-${process.pid}`
      fs.writeFileSync(tmp, `${JSON.stringify(record)}\n`, { mode: 0o600 })
      fs.renameSync(tmp, settings.readyFile)
      try {
        fs.chmodSync(settings.readyFile, 0o600)
      } catch {
        /* ignore */
      }
    } catch (error) {
      log({ kind: 'ready/write-failed', error: describeError(error) })
    }
  }

  // ---- hello / ready 发送 --------------------------------------------------
  const sendHello = () => {
    // token 只在这一帧里出现，永久不写日志。
    sendFrame({
      type: 'hello',
      protocol: PROTOCOL,
      plugin: PLUGIN_NAME,
      agentId: settings.agentId,
      agentName: settings.agentName || undefined,
      role: settings.role,
      token: settings.token,
      pid: process.pid,
      agentDir: settings.agentDir,
      dshHome: settings.dshHome || undefined,
    })
    log({ kind: 'hub/hello-sent', agentId: settings.agentId, socket: settings.hubSocket })
  }

  const maybeSendReady = () => {
    if (disposed || !canSend() || !runtime.ready || !runtime.sessionId || conn.readySent) return
    conn.readySent = true
    const sent = sendFrame({
      type: 'ready',
      protocol: PROTOCOL,
      agentId: settings.agentId,
      role: settings.role,
      sessionId: runtime.sessionId,
      resumed: runtime.resumed,
      recovery: runtime.recovery || null,
      cwd: settings.cwd,
      pid: process.pid,
    })
    log({ kind: 'hub/ready-sent', sessionId: runtime.sessionId, resumed: runtime.resumed, sent })
    if (conn.readyRetryTimer) {
      clearTimeout(conn.readyRetryTimer)
      conn.readyRetryTimer = null
    }
    conn.readyRetryTimer = setTimeout(() => {
      conn.readyRetryTimer = null
      if (disposed || !canSend() || !runtime.ready) return
      // 没等到 ready_result：重发一次，不重建会话。
      if (conn.readySent) {
        conn.readySent = false
        log({ kind: 'hub/ready-retry', sessionId: runtime.sessionId })
        maybeSendReady()
      }
    }, settings.readyRetryMs)
    if (typeof conn.readyRetryTimer.unref === 'function') conn.readyRetryTimer.unref()
  }

  // ---- 连接 hub ------------------------------------------------------------
  const scheduleReconnect = () => {
    if (disposed || conn.reconnectTimer) return
    const delay = Math.min(conn.backoffMs, settings.reconnectMaxMs)
    conn.backoffMs = Math.min(conn.backoffMs * 2, settings.reconnectMaxMs)
    conn.reconnectTimer = setTimeout(() => {
      conn.reconnectTimer = null
      connectHub()
    }, delay)
    if (typeof conn.reconnectTimer.unref === 'function') conn.reconnectTimer.unref()
  }

  const clearHelloTimer = () => {
    if (conn.helloTimer) {
      clearTimeout(conn.helloTimer)
      conn.helloTimer = null
    }
  }

  const destroySocket = () => {
    const socket = conn.socket
    conn.socket = null
    conn.connected = false
    conn.helloAcked = false
    conn.readySent = false
    conn.buffer = ''
    clearHelloTimer()
    if (conn.readyRetryTimer) {
      clearTimeout(conn.readyRetryTimer)
      conn.readyRetryTimer = null
    }
    if (socket) {
      try {
        socket.removeAllListeners()
        socket.destroy()
      } catch {
        /* ignore */
      }
    }
  }

  const onSocketClose = (socket) => {
    if (disposed || conn.socket !== socket) return
    conn.socket = null
    conn.connected = false
    conn.helloAcked = false
    conn.readySent = false
    conn.buffer = ''
    clearHelloTimer()
    if (conn.readyRetryTimer) {
      clearTimeout(conn.readyRetryTimer)
      conn.readyRetryTimer = null
    }
    log({ kind: 'hub/disconnected' })
    failPendingTools(
      'HUB_DISCONNECTED',
      '等待 hub 应答时连接断开，本次操作是否生效未知；重试前先核对平台状态。',
    )
    scheduleReconnect()
  }

  const onHelloTimeout = () => {
    conn.helloTimer = null
    if (disposed || conn.helloAcked) return
    log({ kind: 'hub/hello-timeout', socket: settings.hubSocket })
    destroySocket()
    scheduleReconnect()
  }

  const connectHub = () => {
    if (disposed || conn.socket) return
    const socket = net.createConnection(settings.hubSocket)
    conn.socket = socket
    conn.buffer = ''
    socket.setEncoding('utf8')
    socket.once('connect', () => {
      if (disposed || conn.socket !== socket) return
      conn.connected = true
      conn.helloAcked = false
      conn.readySent = false
      log({ kind: 'hub/connected', socket: settings.hubSocket })
      say(`connected to hub ${settings.hubSocket}`)
      sendHello()
      clearHelloTimer()
      conn.helloTimer = setTimeout(onHelloTimeout, settings.helloTimeoutMs)
      if (typeof conn.helloTimer.unref === 'function') conn.helloTimer.unref()
    })
    socket.on('data', (chunk) => {
      if (disposed || conn.socket !== socket) return
      conn.buffer += chunk
      let index
      while ((index = conn.buffer.indexOf('\n')) >= 0) {
        const line = conn.buffer.slice(0, index)
        conn.buffer = conn.buffer.slice(index + 1)
        if (line.trim()) handleHubLine(line)
      }
      if (conn.buffer.length > 8 * 1024 * 1024) {
        log({ kind: 'hub/frame-too-large', bytes: conn.buffer.length })
        destroySocket()
        scheduleReconnect()
      }
    })
    socket.on('error', (error) => {
      log({
        kind: 'hub/socket-error',
        code: error && error.code,
        error: String(error && error.message ? error.message : error),
      })
    })
    socket.on('close', () => onSocketClose(socket))
  }

  // ---- 收帧 ----------------------------------------------------------------
  const handleHubLine = (line) => {
    let frame
    try {
      frame = JSON.parse(line)
    } catch (error) {
      log({ kind: 'hub/bad-json', error: describeError(error), length: line.length })
      return
    }
    if (!frame || typeof frame !== 'object' || typeof frame.type !== 'string') {
      log({ kind: 'hub/bad-frame', frame: String(line).slice(0, 300) })
      return
    }
    switch (frame.type) {
      case 'hello_result':
        handleHelloResult(frame)
        return
      case 'ready_result':
        handleReadyResult(frame)
        return
      case 'tool_result':
        handleToolResult(frame)
        return
      case 'deliver':
        void handleDeliver(frame)
        return
      case 'ping':
        sendFrame({ type: 'pong', ts: Date.now() })
        return
      case 'error':
        log({ kind: 'hub/error-frame', error: frame.error || null, about: frame.about || null })
        return
      default:
        log({ kind: 'hub/unknown-frame', type: frame.type })
    }
  }

  const handleHelloResult = (frame) => {
    if (frame.ok === true) {
      clearHelloTimer()
      conn.helloAcked = true
      conn.backoffMs = settings.reconnectMinMs
      log({ kind: 'hub/hello-ok', agentId: settings.agentId })
      say('hub accepted hello')
      flushOutbox()
      void ensureAgent()
      maybeSendReady()
      return
    }
    const shape = describeError(frame.error, 'HELLO_REJECTED')
    log({ kind: 'hub/hello-rejected', error: shape })
    say(`hub rejected hello: ${shape.code}: ${shape.message}`)
    destroySocket()
    scheduleReconnect()
  }

  const handleReadyResult = (frame) => {
    if (conn.readyRetryTimer) {
      clearTimeout(conn.readyRetryTimer)
      conn.readyRetryTimer = null
    }
    if (frame.ok === true) {
      log({ kind: 'hub/ready-ok', sessionId: runtime.sessionId })
      say(`hub accepted ready session=${runtime.sessionId}`)
      writeReadyFile()
      flushOutbox()
      announceStatus(runtime.status || 'idle', { reason: 'ready' })
      return
    }
    const shape = describeError(frame.error, 'READY_REJECTED')
    log({ kind: 'hub/ready-rejected', error: shape })
    say(`hub rejected ready: ${shape.code}: ${shape.message}`)
    conn.readySent = false
    // hub 可能暂时不认这个 session（例如重启后还没 hydrate）；保持连接，
    // 隔一会重发 ready，而不是重建会话。
    if (!conn.readyRetryTimer) {
      conn.readyRetryTimer = setTimeout(() => {
        conn.readyRetryTimer = null
        if (!disposed && canSend() && runtime.ready) maybeSendReady()
      }, settings.readyRetryMs)
      if (typeof conn.readyRetryTimer.unref === 'function') conn.readyRetryTimer.unref()
    }
  }

  const handleToolResult = (frame) => {
    const requestId = String(frame.requestId || '')
    const entry = pendingTools.get(requestId)
    if (!entry) {
      log({ kind: 'tool/orphan-result', requestId, ok: frame.ok !== false })
      return
    }
    pendingTools.delete(requestId)
    if (frame.ok === false) {
      entry.reject(new Error(formatHubToolError(entry.tool, frame.error)))
      return
    }
    entry.resolve(normalizeToolResult(entry.tool, frame.result))
  }

  // ---- deliver（M1 直聊用） ------------------------------------------------
  const handleDeliver = async (frame) => {
    const inputId = frame.inputId === undefined ? null : frame.inputId
    const respond = (payload) => {
      // hub（hub/agent-manager.ts）用 requestId 关联 deliver 的 Promise；
      // 没有 requestId 的旧 hub 只依赖 inputId，两个都带。
      sendFrame({ type: 'deliver_result', requestId: frame.requestId, inputId, ...payload })
    }
    if (!runtime.ready || !runtime.agent) {
      log({ kind: 'deliver/not-ready', inputId, mode: frame.mode })
      respond({
        ok: false,
        applied: null,
        error: { code: 'NOT_READY', message: 'agent 尚未就绪（会话仍在启动），请稍后重试投递。' },
      })
      return
    }
    if (frame.mode !== 'steer' && frame.mode !== 'followup') {
      log({ kind: 'deliver/bad-mode', inputId, mode: frame.mode })
      respond({
        ok: false,
        applied: null,
        error: { code: 'BAD_MODE', message: `不支持的投递模式 ${String(frame.mode)}；driver 支持 steer / followup。` },
      })
      return
    }
    const text = typeof frame.text === 'string' ? frame.text : String(frame.text ?? '')
    if (!text) {
      respond({ ok: false, applied: null, error: { code: 'EMPTY_TEXT', message: 'deliver.text 为空，未投递。' } })
      return
    }
    const message = {
      id: `ag-msg-${++messageSeq}-${crypto.randomUUID().slice(0, 8)}`,
      role: 'user',
      content: [{ type: 'text', text }],
      source: { kind: 'ag-hub' },
    }
    try {
      const returned = runtime.agent[frame.mode](message)
      if (returned && typeof returned.then === 'function') await returned
      log({ kind: 'deliver/applied', inputId, mode: frame.mode, messageId: message.id, textLength: text.length })
      respond({ ok: true, applied: frame.mode, messageId: message.id })
    } catch (error) {
      const shape = describeError(error, 'DELIVER_FAILED')
      log({ kind: 'deliver/failed', inputId, mode: frame.mode, error: shape })
      respond({ ok: false, applied: null, error: { code: shape.code, message: shape.message } })
    }
  }

  // ---- 工具：把调用转发给 hub ----------------------------------------------
  const callHubTool = (toolName, args, exec) =>
    new Promise((resolve, reject) => {
      if (disposed) {
        reject(new Error(`[HUB_DISPOSED] driver 插件已卸载，${toolName} 未发出。`))
        return
      }
      if (!runtime.ready) {
        reject(new Error(`[NOT_READY] 平台 agent 尚未就绪，${toolName} 未发出；请稍后重试。`))
        return
      }
      if (!canSend()) {
        reject(new Error(`[HUB_DOWN] 与平台 hub 的连接未就绪，${toolName} 未发出；请稍后重试。`))
        return
      }
      const requestId = `tc-${++toolCallSeq}-${crypto.randomUUID().slice(0, 8)}`
      let settled = false
      let timer = null
      let onAbort = null
      const cleanup = () => {
        if (timer) clearTimeout(timer)
        if (onAbort && exec && exec.signal) exec.signal.removeEventListener('abort', onAbort)
        pendingTools.delete(requestId)
      }
      const settle = (fn, value) => {
        if (settled) return
        settled = true
        cleanup()
        fn(value)
      }
      timer = setTimeout(() => {
        settle(
          reject,
          new Error(`[HUB_TIMEOUT] 等待 hub 应答 ${toolName} 超过 ${settings.toolTimeoutMs}ms，结果未知；重试前先核对平台状态。`),
        )
      }, settings.toolTimeoutMs)
      if (typeof timer.unref === 'function') timer.unref()
      if (exec && exec.signal) {
        onAbort = () => settle(reject, makeAbortError())
        if (exec.signal.aborted) {
          onAbort()
          return
        }
        exec.signal.addEventListener('abort', onAbort, { once: true })
      }
      pendingTools.set(requestId, {
        requestId,
        tool: toolName,
        resolve: (value) => settle(resolve, value),
        reject: (error) => settle(reject, error),
      })
      const sent = sendFrame({
        type: 'tool_call',
        requestId,
        agentId: settings.agentId,
        sessionId: runtime.sessionId,
        tool: toolName,
        args: args && typeof args === 'object' ? args : {},
      })
      if (!sent) {
        settle(reject, new Error(`[HUB_DOWN] 与平台 hub 的连接已断开，${toolName} 未发出；请稍后重试。`))
      }
    })

  for (const toolDef of PLATFORM_TOOLS) {
    try {
      const dispose = ctx.tools.register({
        name: toolDef.name,
        description: toolDef.description,
        parameters: toolDef.parameters,
        output: {
          schema: RESULT_SCHEMA,
          render: (_args, value) => [{ type: 'text', text: renderResultText(value) }],
        },
        isConcurrencySafe: () => true,
        execute: async (args, exec) => callHubTool(toolDef.name, args, exec),
      })
      if (typeof dispose === 'function') disposers.push(dispose)
      log({ kind: 'tool/registered', tool: toolDef.name })
    } catch (error) {
      log({ kind: 'tool/register-failed', tool: toolDef.name, error: describeError(error) })
      say(`failed to register ${toolDef.name}: ${describeError(error).message}`)
    }
  }

  // ---- agent 创建 / 恢复 ---------------------------------------------------
  const scheduleAgentRetry = () => {
    if (disposed || acquireTimer) return
    runtime.bootAttempts += 1
    const delay = Math.min(
      settings.agentRetryMs,
      settings.agentRetryInitialMs * 2 ** Math.max(0, runtime.bootAttempts - 1),
    )
    acquireTimer = setTimeout(() => {
      acquireTimer = null
      void ensureAgent()
    }, delay)
    if (typeof acquireTimer.unref === 'function') acquireTimer.unref()
  }

  const announceStatus = (status, extra = {}) => {
    if (!runtime.sessionId) return
    sendOrQueue({
      type: 'event',
      event: 'status',
      agentId: settings.agentId,
      sessionId: runtime.sessionId,
      status,
      ts: Date.now(),
      ...extra,
    })
  }

  async function ensureAgent() {
    if (disposed || runtime.ready || runtime.acquiring) return
    runtime.acquiring = true
    const route = {}
    if (settings.provider) route.provider = settings.provider
    if (settings.model) route.model = settings.model
    const agentOptions = Object.keys(route).length > 0 ? route : undefined
    try {
      fs.mkdirSync(settings.cwd, { recursive: true })
      let handle = null
      let resumed = false
      let recovery = null
      if (settings.sessionId) {
        try {
          handle = await ctx.agents.resume({
            resumeSessionId: settings.sessionId,
            ...(agentOptions ? { agentOptions } : {}),
          })
          resumed = true
          log({ kind: 'agent/resumed', requestedSessionId: settings.sessionId, sessionId: String(handle.agent.id) })
          say(`resumed session ${String(handle.agent.id)}`)
        } catch (error) {
          runtime.resumeAttempts += 1
          const shape = describeError(error, 'RESUME_FAILED')
          log({
            kind: 'agent/resume-failed',
            sessionId: settings.sessionId,
            attempt: runtime.resumeAttempts,
            error: shape,
          })
          say(`resume ${settings.sessionId} failed: ${shape.code}: ${shape.message}`)
          if (!settings.resumeFallback) throw error
          recovery = { mode: 'created-after-resume-error', sessionId: settings.sessionId, error: shape }
        }
      }
      if (!handle) {
        handle = await ctx.agents.create({
          sessionId: makeSessionId(settings.agentId),
          meta: { cwd: settings.cwd },
          ...(agentOptions ? { agentOptions } : {}),
        })
        log({ kind: 'agent/created', sessionId: String(handle.agent.id), cwd: settings.cwd, agentOptions })
        say(`created session ${String(handle.agent.id)} cwd=${settings.cwd}`)
      }
      if (disposed) {
        try {
          await handle.dispose()
        } catch {
          /* ignore */
        }
        return
      }
      runtime.handle = handle
      runtime.agent = handle.agent
      runtime.sessionId = String(handle.agent.id)
      runtime.resumed = resumed
      runtime.recovery = recovery
      runtime.status = String(handle.agent.status ?? 'idle')
      runtime.ready = true
      runtime.bootAttempts = 0
      runtime.resumeAttempts = 0
      // ready 先发，hub 才能把 sessionId 记到该 agent 上。
      maybeSendReady()
      announceStatus(runtime.status, { reason: 'bootstrap' })
    } catch (error) {
      const shape = describeError(error, 'AGENT_BOOT_FAILED')
      log({ kind: 'agent/boot-failed', error: shape, sessionId: settings.sessionId || null })
      say(`agent boot failed: ${shape.code}: ${shape.message}; retrying (attempt ${runtime.bootAttempts + 1})`)
      sendOrQueue({
        type: 'event',
        event: 'status',
        agentId: settings.agentId,
        sessionId: runtime.sessionId || settings.sessionId || null,
        status: 'error',
        error: shape,
        ts: Date.now(),
      })
      scheduleAgentRetry()
    } finally {
      runtime.acquiring = false
    }
  }

  // ---- Host 事件：turn / status --------------------------------------------
  const offSession = ctx.on('session/event', (session, event) => {
    try {
      if (disposed || !runtime.ready) return
      const sessionId = String(session && session.id !== undefined ? session.id : session)
      if (sessionId !== runtime.sessionId) return
      const type = event && event.type
      const data = event && event.data && typeof event.data === 'object' ? event.data : {}
      const at = event && typeof event.time === 'number' ? event.time : Date.now()
      if (type === 'turn/start') {
        sendOrQueue({
          type: 'event',
          event: 'turn.started',
          agentId: settings.agentId,
          sessionId,
          turn: data.turn ?? null,
          ts: at,
        })
      } else if (type === 'turn/end') {
        const reason = data.reason && typeof data.reason === 'object' ? data.reason.kind : data.reason
        sendOrQueue({
          type: 'event',
          event: 'turn.finished',
          agentId: settings.agentId,
          sessionId,
          turn: data.turn ?? null,
          reason: reason === undefined ? null : String(reason),
          ts: at,
        })
      }
    } catch (error) {
      log({ kind: 'event/session-failed', error: describeError(error) })
    }
  })

  const offStatus = ctx.on('agent/status', (payload) => {
    try {
      if (disposed || !runtime.ready) return
      const agent = payload && payload.agent
      const sessionId = agent ? String(agent.id) : ''
      if (!sessionId || sessionId !== runtime.sessionId) return
      const status = payload && payload.status
      if (typeof status !== 'string' || status === runtime.status) return
      runtime.status = status
      announceStatus(status)
    } catch (error) {
      log({ kind: 'event/status-failed', error: describeError(error) })
    }
  })
  disposers.push(offSession, offStatus)

  // ---- 生命周期清理 --------------------------------------------------------
  ctx.effect(() => {
    return async () => {
      if (disposed) return
      disposed = true
      log({ kind: 'plugin/disposing' })
      if (acquireTimer) {
        clearTimeout(acquireTimer)
        acquireTimer = null
      }
      if (conn.reconnectTimer) {
        clearTimeout(conn.reconnectTimer)
        conn.reconnectTimer = null
      }
      if (conn.readyRetryTimer) {
        clearTimeout(conn.readyRetryTimer)
        conn.readyRetryTimer = null
      }
      clearHelloTimer()
      failPendingTools('HUB_DISPOSED', 'driver 插件已卸载，操作结果未知；重连后先核对平台状态。')
      destroySocket()
      outbox.length = 0
      for (const dispose of disposers.splice(0)) {
        try {
          if (typeof dispose === 'function') dispose()
        } catch {
          /* ignore */
        }
      }
      try {
        fs.rmSync(settings.readyFile, { force: true })
      } catch {
        /* ignore */
      }
      const handle = runtime.handle
      runtime.handle = null
      runtime.agent = null
      runtime.ready = false
      if (handle) {
        try {
          await handle.dispose()
          log({ kind: 'agent/disposed', sessionId: runtime.sessionId })
        } catch (error) {
          log({ kind: 'agent/dispose-failed', error: describeError(error) })
        }
      }
      log({ kind: 'plugin/disposed' })
    }
  }, `${PLUGIN_NAME}.lifecycle()`)

  // ---- start ---------------------------------------------------------------
  log({
    kind: 'plugin/starting',
    agentId: settings.agentId,
    agentName: settings.agentName || null,
    role: settings.role,
    hubSocket: settings.hubSocket,
    agentDir: settings.agentDir,
    requestedSessionId: settings.sessionId || null,
    cwd: settings.cwd,
    dshHome: settings.dshHome,
    provider: settings.provider || null,
    model: settings.model || null,
  })
  say(`starting agent=${settings.agentId} role=${settings.role} hub=${settings.hubSocket}`)
  connectHub()
}

/** 仅供测试/诊断，不属于 Host 插件契约。 */
export const internals = {
  ECHO_TOOL,
  ROOM_SAY_TOOL,
  PLATFORM_TOOLS,
  RESULT_SCHEMA,
  makeSessionId,
  renderResultText,
  formatHubToolError,
}
