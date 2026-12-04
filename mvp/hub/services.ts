import * as agent from '../modules/agent/index.ts'
import { createDelivery, type Delivery } from '../modules/delivery/index.ts'
import { createInbox, type Inbox } from '../modules/inbox/index.ts'
import { createRooms, type Rooms } from '../modules/rooms/index.ts'
import { createTodos, type Todos } from '../modules/todos/index.ts'
import * as containers from '../modules/containers/index.ts'
import * as work from '../modules/work/index.ts'
import * as knowledge from '../modules/work/knowledge.ts'
import * as workspace from '../modules/workspace/index.ts'
import type { Store } from '../platform/store.ts'

export interface Services {
  store: Store
  work: typeof work
  rooms: Rooms
  delivery: Delivery
  inbox: Inbox
  agent: typeof agent
  workspace: typeof workspace
  containers: typeof containers
  todos: Todos
  knowledge: typeof knowledge
}

export function createServices(store: Store): Services {
  work.initWork(store)
  workspace.initWorkspace(store)
  containers.initContainers(store)
  knowledge.initKnowledge(store)
  const rooms = createRooms(store)
  const delivery = createDelivery({ rooms, store })
  const inbox = createInbox(store)
  const todos = createTodos(store, { rooms })
  return { store, work, rooms, delivery, inbox, agent, workspace, containers, todos, knowledge }
}

export function disposeServices(): void {
  work.disposeWork()
  workspace.disposeWorkspace()
  containers.disposeContainers()
  knowledge.disposeKnowledge()
}
