// containers 模块测试。
//
// 两层：
//   1. 参数校验 / 端口分配 / docker 命令拼装 / 服务状态机：注入 FakeDocker，不依赖 docker；
//   2. 真机：detectDocker() 探测，docker 不可用则 skip 并注明原因（离线也能跑第 1 层）。
//
// 真机用例只用本机已有镜像：scratch（Dockerfile 无 FROM 依赖）与 alpine:latest（有缓存才跑），
// 不拉网络镜像。

import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { after, before, beforeEach, test } from 'node:test'
import { openStore, type Store } from '../platform/store.ts'
import {
  allocateHostPorts,
  buildImage,
  cloneBootstrapCommand,
  composeDockerBuildArgs,
  composeDockerCreateArgs,
  containerLogs,
  createContainer,
  detectDocker,
  disposeContainers,
  execInContainer,
  getProjectConfig,
  initContainers,
  inspectContainer,
  isContainerError,
  listContainers,
  listImages,
  removeContainer,
  removeImage,
  setProjectConfig,
  startContainer,
  stopContainer,
  type CommandResult,
  type ContainerError,
  type DockerRunner,
  type ImageInfo,
  type ProjectContainerConfigPatch,
} from '../modules/containers/index.ts'

class FakeDocker {
  calls: string[][] = []
  queue: CommandResult[] = []

  push(result: Partial<CommandResult> = {}): void {
    this.queue.push({ code: 0, stdout: '', stderr: '', timedOut: false, ...result })
  }

  reset(): void {
    this.calls = []
    this.queue = []
  }

  readonly run: DockerRunner = async (args) => {
    this.calls.push([...args])
    return this.queue.shift() ?? { code: 0, stdout: '', stderr: '', timedOut: false }
  }
}

let tmpRoot = ''
let homeDir = ''
let store: Store
const fake = new FakeDocker()

before(() => {
  tmpRoot = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'ag-containers-test-')))
  homeDir = path.join(tmpRoot, 'workspaces')
  store = openStore(':memory:')
  initContainers(store, { homeDir, runner: fake.run })
})

beforeEach(() => {
  fake.reset()
})

after(() => {
  disposeContainers()
  store.close()
  fs.rmSync(tmpRoot, { recursive: true, force: true })
})

function projectRoot(projectId: string): string {
  const root = path.join(homeDir, projectId)
  fs.mkdirSync(path.join(root, 'repo'), { recursive: true })
  fs.writeFileSync(path.join(root, 'repo', 'Dockerfile'), 'FROM scratch\n')
  return root
}

function configureProject(projectId: string, patch: ProjectContainerConfigPatch = {}): string {
  const root = projectRoot(projectId)
  setProjectConfig(projectId, {
    rootDir: root,
    portRange: { start: 43000, end: 43009 },
    ...patch,
  })
  return root
}

async function fakeBuild(projectId: string, tag = 'v1'): Promise<ImageInfo> {
  const root = projectRoot(projectId)
  fake.push({ code: 0, stdout: 'Successfully built\n' })
  return buildImage({ projectId, tag, context: path.join(root, 'repo') })
}

function expectSyncError(fn: () => unknown, code: ContainerError['code']): void {
  assert.throws(fn, (error: unknown) => {
    assert.ok(isContainerError(error), `期望 ContainerError，实际：${String(error)}`)
    assert.equal(error.code, code, `期望错误码 ${code}，实际 ${error.code}：${error.message}`)
    return true
  })
}

async function expectCode(promise: Promise<unknown>, code: ContainerError['code']): Promise<ContainerError> {
  try {
    await promise
  } catch (error) {
    assert.ok(isContainerError(error), `期望 ContainerError，实际：${String(error)}`)
    assert.equal(error.code, code, `期望错误码 ${code}，实际 ${error.code}：${error.message}`)
    return error
  }
  assert.fail(`期望抛出 ${code}，但调用成功了`)
}

function hasLocalImage(reference: string): boolean {
  try {
    execFileSync('docker', ['image', 'inspect', reference], { stdio: 'ignore', timeout: 10_000 })
    return true
  } catch {
    return false
  }
}

// ---------------------------------------------------------------------------
// 配置与纯函数
// ---------------------------------------------------------------------------

test('项目容器配置：默认值、持久化与校验', () => {
  const defaults = getProjectConfig('cfg')
  assert.equal(defaults.enabled, true)
  assert.equal(defaults.imagePrefix, 'cfg')
  assert.deepEqual(defaults.portRange, { start: 41000, end: 41099 })
  assert.equal(defaults.cpus, 2)
  assert.equal(defaults.memory, '2g')
  assert.equal(defaults.rootDir, path.join(homeDir, 'cfg'))

  const saved = setProjectConfig('cfg', {
    portRange: { start: 42000, end: 42009 },
    cpus: 1.5,
    memory: '512m',
    allowNetwork: false,
    imagePrefix: 'team/cfg',
    defaultImage: 'v1',
    repoUrl: 'https://example.com/team/cfg.git',
  })
  assert.deepEqual(saved.portRange, { start: 42000, end: 42009 })
  assert.equal(saved.imagePrefix, 'team/cfg')
  assert.ok(fs.existsSync(saved.rootDir))

  const reloaded = getProjectConfig('cfg')
  assert.deepEqual(reloaded, saved)

  expectSyncError(() => setProjectConfig('cfg', { portRange: { start: 42010, end: 42000 } }), 'PORT_RANGE_INVALID')
  expectSyncError(() => setProjectConfig('cfg', { portRange: { start: 0, end: 10 } }), 'PORT_RANGE_INVALID')
  expectSyncError(() => setProjectConfig('cfg', { cpus: 0 }), 'VALIDATION_ERROR')
  expectSyncError(() => setProjectConfig('cfg', { memory: 'lots' }), 'VALIDATION_ERROR')
  expectSyncError(() => setProjectConfig('cfg', { imagePrefix: 'Team/App' }), 'VALIDATION_ERROR')
  expectSyncError(() => setProjectConfig('cfg', { repoUrl: 'file:///etc/passwd' }), 'VALIDATION_ERROR')
  expectSyncError(() => setProjectConfig('bad/project', { cpus: 1 }), 'VALIDATION_ERROR')
})

test('docker 命令拼装：build / create mount / create clone', () => {
  const build = composeDockerBuildArgs({
    projectId: 'p',
    reference: 'team/app:v1',
    context: '/ctx',
    dockerfile: '/ctx/Dockerfile',
    ref: 'main',
    buildArgs: { NODE_ENV: 'production' },
    noCache: true,
    platform: 'linux/arm64',
  })
  assert.equal(build[0], 'build')
  assert.deepEqual(build.slice(1, 4), ['-f', '/ctx/Dockerfile', '-t'])
  assert.equal(build[4], 'team/app:v1')
  assert.ok(build.includes('ag.project=p'))
  assert.ok(build.includes('ag.ref=main'))
  assert.ok(build.includes('NODE_ENV=production'))
  assert.ok(build.includes('--no-cache'))
  assert.ok(build.includes('--platform'))
  assert.equal(build.at(-1), '/ctx')

  const mount = composeDockerCreateArgs({
    projectId: 'p',
    containerId: 'c_one',
    imageReference: 'team/app:v1',
    mode: 'mount',
    createdBy: 'ada',
    mounts: [{ source: '/ws/repo', target: '/workspace' }],
    env: { FOO: 'bar' },
    portMappings: [{ containerPort: 3000, hostPort: 41000 }],
    cpus: 1.5,
    memory: '1g',
    workdir: '/workspace',
    allowNetwork: false,
  })
  assert.equal(mount[0], 'create')
  assert.equal(mount[mount.indexOf('--name') + 1], 'ag_c_one')
  assert.ok(mount.includes('/ws/repo:/workspace'))
  assert.ok(mount.includes('FOO=bar'))
  assert.ok(mount.includes('41000:3000'))
  assert.ok(mount.includes('--cpus'))
  assert.ok(mount.includes('1.5'))
  assert.ok(mount.includes('--memory'))
  assert.ok(mount.includes('--network'))
  assert.ok(mount.includes('none'))
  assert.equal(mount.at(-1), 'team/app:v1')

  const clone = composeDockerCreateArgs({
    projectId: 'p',
    containerId: 'c_two',
    imageReference: 'team/app:v1',
    mode: 'clone',
    createdBy: 'ada',
    env: { AG_CLONE_URL: 'https://example.com/repo.git', AG_CLONE_REF: 'feat/x' },
    command: cloneBootstrapCommand(),
    workdir: '/workspace',
    allowNetwork: true,
  })
  assert.ok(clone.includes('ag.mode=clone'))
  assert.ok(clone.includes('AG_CLONE_URL=https://example.com/repo.git'))
  assert.ok(!clone.includes('-v'))
  assert.equal(clone.at(-3), '/bin/sh')
  assert.equal(clone.at(-1), cloneBootstrapCommand()[2])
})

test('端口段分配：自动跳过、显式端口、耗尽与冲突', () => {
  const range = { start: 41000, end: 41005 }
  const mappings = allocateHostPorts(range, [41000, 41002], [{ containerPort: 3000 }, { containerPort: 3001 }])
  assert.deepEqual(mappings, [
    { containerPort: 3000, hostPort: 41001 },
    { containerPort: 3001, hostPort: 41003 },
  ])

  assert.deepEqual(allocateHostPorts(range, [41000], [{ containerPort: 3000, hostPort: 41005 }]), [
    { containerPort: 3000, hostPort: 41005 },
  ])

  expectSyncError(() => allocateHostPorts({ start: 41000, end: 41000 }, [41000], [{ containerPort: 3000 }]), 'PORT_RANGE_EXHAUSTED')
  expectSyncError(
    () => allocateHostPorts(range, [41000], [{ containerPort: 3000, hostPort: 50000 }]),
    'PORT_NOT_AVAILABLE',
  )
  expectSyncError(
    () => allocateHostPorts(range, [41000], [{ containerPort: 3000, hostPort: 41000 }]),
    'PORT_NOT_AVAILABLE',
  )
  expectSyncError(
    () => allocateHostPorts(range, [], [{ containerPort: 3000 }, { containerPort: 3000 }]),
    'VALIDATION_ERROR',
  )
  expectSyncError(() => allocateHostPorts(range, [], [{ containerPort: 70000 }]), 'VALIDATION_ERROR')
})

// ---------------------------------------------------------------------------
// 镜像
// ---------------------------------------------------------------------------

test('buildImage：构建成功入库，失败 / 缺 Dockerfile / 上下文越界可区分', async () => {
  const projectId = 'img1'
  const root = configureProject(projectId)

  const image = await fakeBuild(projectId, 'v1')
  assert.equal(image.tag, `${projectId}:v1`)
  assert.equal(image.reference, `${projectId}:v1`)
  assert.equal(listImages(projectId).length, 1)
  const buildCall = fake.calls[0]
  assert.ok(buildCall)
  assert.equal(buildCall[0], 'build')
  assert.ok(buildCall.includes(`${projectId}:v1`))
  assert.equal(buildCall.at(-1), path.join(root, 'repo'))

  // 不传 context 时默认用 <rootDir>/repo。
  fake.push()
  const defaultContext = await buildImage({ projectId, tag: 'defaultctx' })
  assert.equal(defaultContext.tag, `${projectId}:defaultctx`)
  assert.equal(fake.calls.at(-1)?.at(-1), path.join(root, 'repo'))

  fake.push({ code: 1, stderr: 'Dockerfile parse error' })
  await expectCode(buildImage({ projectId, tag: 'broken', context: path.join(root, 'repo') }), 'DOCKER_FAILED')

  fake.push({ code: 127, spawnError: 'ENOENT', stderr: '' })
  await expectCode(buildImage({ projectId, tag: 'nodocker', context: path.join(root, 'repo') }), 'DOCKER_UNAVAILABLE')

  await expectCode(buildImage({ projectId, tag: 'bad tag' }), 'VALIDATION_ERROR')

  fs.rmSync(path.join(root, 'repo', 'Dockerfile'))
  await expectCode(buildImage({ projectId, tag: 'nodf', context: path.join(root, 'repo') }), 'DOCKERFILE_MISSING')

  const outside = path.join(tmpRoot, 'outside-context')
  fs.mkdirSync(outside, { recursive: true })
  fs.writeFileSync(path.join(outside, 'Dockerfile'), 'FROM scratch\n')
  await expectCode(buildImage({ projectId, tag: 'outside', context: outside }), 'VALIDATION_ERROR')

  setProjectConfig(projectId, { enabled: false })
  await expectCode(buildImage({ projectId, tag: 'disabled', context: path.join(root, 'repo') }), 'PROJECT_DISABLED')
})

// ---------------------------------------------------------------------------
// 容器创建
// ---------------------------------------------------------------------------

test('createContainer mount：镜像解析、端口分配、参数校验', async () => {
  const projectId = 'ct1'
  const root = configureProject(projectId)
  const image = await fakeBuild(projectId, 'v1')

  fake.push({ code: 0, stdout: 'docker-container-id' })
  const first = await createContainer({
    projectId,
    createdBy: 'ada',
    image: image.id,
    mode: 'mount',
    mounts: [{ source: 'repo', target: '/workspace' }],
    env: { FOO: 'bar' },
    ports: [3000],
    start: false,
  })
  assert.equal(first.status, 'created')
  assert.equal(first.mode, 'mount')
  assert.equal(first.imageId, image.id)
  assert.deepEqual(first.portMappings, [{ containerPort: 3000, hostPort: 43000 }])
  assert.equal(first.dockerName, `ag_${first.id}`)
  assert.ok(fake.calls.at(-1)?.includes(`${root}/repo:/workspace`))

  // 第二个容器：用短 tag 指定镜像，自动拿下一个端口。
  fake.push()
  const second = await createContainer({
    projectId,
    createdBy: 'bob',
    image: 'v1',
    mode: 'mount',
    mounts: [{ source: path.join(root, 'repo'), target: '/work' }],
    ports: [{ containerPort: 3001 }],
    start: false,
  })
  assert.deepEqual(second.portMappings, [{ containerPort: 3001, hostPort: 43001 }])
  assert.equal(listContainers({ projectId }).length, 2)
  assert.equal(listContainers({ projectId, status: 'created' }).length, 2)

  // 项目默认镜像。
  setProjectConfig(projectId, { defaultImage: 'v1' })
  fake.push()
  const third = await createContainer({
    projectId,
    createdBy: 'ada',
    mode: 'mount',
    mounts: [{ source: 'repo', target: '/workspace' }],
    start: false,
  })
  assert.equal(third.imageId, image.id)

  // 校验分支（都在调用 docker 之前失败）。
  await expectCode(
    createContainer({ projectId, createdBy: 'ada', image: 'v1', mode: 'mount', start: false }),
    'MOUNT_NOT_ALLOWED',
  )
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: 'repo', target: '/workspace' }],
      cpus: 0,
    }),
    'VALIDATION_ERROR',
  )
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: 'repo', target: '/workspace' }],
      memory: 'much',
    }),
    'VALIDATION_ERROR',
  )
  await expectCode(
    createContainer({ projectId, createdBy: 'ada', image: 'missing', mode: 'mount', start: false }),
    'IMAGE_NOT_FOUND',
  )
  const outside = path.join(tmpRoot, 'outside-mount')
  fs.mkdirSync(outside, { recursive: true })
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: outside, target: '/workspace' }],
      start: false,
    }),
    'MOUNT_NOT_ALLOWED',
  )
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: 'no-such-dir', target: '/workspace' }],
      start: false,
    }),
    'VALIDATION_ERROR',
  )
})

test('createContainer clone：两种模式参数与端口耗尽', async () => {
  const projectId = 'ct2'
  const root = configureProject(projectId, { portRange: { start: 43100, end: 43100 } })
  await fakeBuild(projectId, 'v1')

  await expectCode(
    createContainer({ projectId, createdBy: 'ada', image: 'v1', mode: 'clone', start: false }),
    'REPO_URL_MISSING',
  )

  setProjectConfig(projectId, { repoUrl: 'https://example.com/team/app.git' })
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'clone',
      mounts: [{ source: 'repo', target: '/workspace' }],
      start: false,
    }),
    'VALIDATION_ERROR',
  )

  fake.push()
  const cloned = await createContainer({
    projectId,
    createdBy: 'ada',
    image: 'v1',
    mode: 'clone',
    ref: 'feat/x',
    start: false,
  })
  assert.equal(cloned.mode, 'clone')
  assert.equal(cloned.ref, 'feat/x')
  const cloneCall = fake.calls.at(-1)
  assert.ok(cloneCall)
  assert.ok(cloneCall.includes('AG_CLONE_URL=https://example.com/team/app.git'))
  assert.ok(cloneCall.includes('AG_CLONE_REF=feat/x'))
  assert.ok(cloneCall.includes('/bin/sh'))
  assert.equal(cloneCall.at(-1), cloneBootstrapCommand()[2])
  assert.ok(!cloneCall.includes('-v'))

  // 端口段只有 1 个端口，第二个带端口映射的容器创建会先失败。
  fake.push()
  const occupying = await createContainer({
    projectId,
    createdBy: 'ada',
    image: 'v1',
    mode: 'mount',
    mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
    ports: [3000],
    start: false,
  })
  assert.deepEqual(occupying.portMappings, [{ containerPort: 3000, hostPort: 43100 }])
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
      ports: [3000],
      start: false,
    }),
    'PORT_RANGE_EXHAUSTED',
  )

  // 保留端口在容器销毁后释放。
  fake.push()
  await removeContainer(occupying.id)
  fake.push()
  const reused = await createContainer({
    projectId,
    createdBy: 'ada',
    image: 'v1',
    mode: 'mount',
    mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
    ports: [3000],
    start: false,
  })
  assert.deepEqual(reused.portMappings, [{ containerPort: 3000, hostPort: 43100 }])
})

// ---------------------------------------------------------------------------
// 生命周期
// ---------------------------------------------------------------------------

test('容器生命周期：start / exec / logs / inspect / stop / remove', async () => {
  const projectId = 'life'
  const root = configureProject(projectId)
  const image = await fakeBuild(projectId, 'v1')

  fake.push() // create
  fake.push() // start
  const container = await createContainer({
    projectId,
    createdBy: 'ada',
    image: image.id,
    mode: 'mount',
    mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
    ports: [3000],
  })
  assert.equal(container.status, 'running')
  assert.equal(fake.calls.at(-1)?.[0], 'start')

  fake.push({ code: 0, stdout: 'hi\n' })
  const executed = await execInContainer({ containerId: container.id, command: 'echo hi' })
  assert.deepEqual(executed, { code: 0, stdout: 'hi\n', stderr: '', timedOut: false })
  assert.deepEqual(fake.calls.at(-1), ['exec', container.dockerName, '/bin/sh', '-c', 'echo hi'])

  fake.push({ code: 0, stdout: 'array\n' })
  assert.equal((await execInContainer({ containerId: container.id, command: ['echo', 'array'] })).stdout, 'array\n')
  assert.deepEqual(fake.calls.at(-1), ['exec', container.dockerName, 'echo', 'array'])

  fake.push({ code: 0, stdout: 'container log\n' })
  assert.equal(await containerLogs({ containerId: container.id, tail: 20 }), 'container log\n')
  assert.deepEqual(fake.calls.at(-1), ['logs', '--tail', '20', container.dockerName])

  fake.push({ code: 0, stdout: '[{"State":{"Status":"running"}}]' })
  const inspected = await inspectContainer(container.id)
  assert.equal(inspected.exists, true)
  assert.deepEqual(inspected.docker, { State: { Status: 'running' } })

  fake.push({ code: 1, stderr: 'Error: No such object: ' + container.dockerName })
  const missing = await inspectContainer(container.id)
  assert.equal(missing.exists, false)
  assert.equal(missing.docker, null)

  fake.push()
  assert.equal((await stopContainer(container.id)).status, 'stopped')
  fake.push()
  assert.equal((await startContainer(container.id)).status, 'running')

  fake.push({ code: 0 })
  assert.equal((await removeContainer(container.id)).status, 'removed')
  const callsAfterRemove = fake.calls.length
  assert.equal((await removeContainer(container.id)).status, 'removed')
  assert.equal(fake.calls.length, callsAfterRemove)
  assert.equal(listContainers({ projectId })[0]?.status, 'removed')

  await expectCode(execInContainer({ containerId: container.id, command: 'true' }), 'CONTAINER_NOT_FOUND')
  await expectCode(containerLogs({ containerId: 'c_missing' }), 'CONTAINER_NOT_FOUND')
  await expectCode(startContainer('c_missing'), 'CONTAINER_NOT_FOUND')
  await expectCode(stopContainer('c_missing'), 'CONTAINER_NOT_FOUND')
  await expectCode(removeContainer('c_missing'), 'CONTAINER_NOT_FOUND')
})

test('容器创建/启动失败的错误传播', async () => {
  const projectId = 'fail'
  const root = configureProject(projectId)
  await fakeBuild(projectId, 'v1')

  fake.push({ code: 1, stderr: 'Error response from daemon: invalid mount config' })
  await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
      start: false,
    }),
    'DOCKER_FAILED',
  )

  fake.push() // create 成功
  fake.push({ code: 1, stderr: 'Error response from daemon: no such image' })
  const error = await expectCode(
    createContainer({
      projectId,
      createdBy: 'ada',
      image: 'v1',
      mode: 'mount',
      mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
    }),
    'DOCKER_FAILED',
  )
  assert.ok(error.message.includes('启动容器'))
  // 登记保留为 created，方便重试或清理。
  assert.equal(listContainers({ projectId }).at(-1)?.status, 'created')
})

test('removeImage：使用中拒绝，销毁容器后可删', async () => {
  const projectId = 'img2'
  const root = configureProject(projectId)
  const image = await fakeBuild(projectId, 'v1')

  fake.push()
  const container = await createContainer({
    projectId,
    createdBy: 'ada',
    image: image.id,
    mode: 'mount',
    mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
    start: false,
  })
  await expectCode(removeImage(image.id), 'IMAGE_IN_USE')

  fake.push()
  await removeContainer(container.id)
  fake.push()
  await removeImage(image.id)
  assert.equal(listImages(projectId).length, 0)
  assert.deepEqual(fake.calls.at(-1), ['rmi', '-f', `${projectId}:v1`])
  await expectCode(removeImage(image.id), 'IMAGE_NOT_FOUND')
})

// ---------------------------------------------------------------------------
// 真机（docker 不可用 / 镜像缺失时 skip）
// ---------------------------------------------------------------------------

test('docker 真机：scratch 镜像构建 + 容器创建 / inspect / exec / 销毁', async (t) => {
  const availability = await detectDocker()
  if (!availability.available) {
    t.skip(`docker 不可用（${availability.error ?? '未知原因'}），跳过真机容器测试`)
    return
  }
  t.diagnostic(`docker ${availability.version ?? ''}`)

  initContainers(store, { homeDir })
  const projectId = 'real1'
  const root = projectRoot(projectId)
  fs.writeFileSync(
    path.join(root, 'repo', 'Dockerfile'),
    `FROM scratch\nLABEL ag.test="${projectId}"\nCMD ["/noop"]\n`,
  )
  setProjectConfig(projectId, { rootDir: root, portRange: { start: 41900, end: 41909 } })

  let imageId = ''
  let containerId = ''
  try {
    const image = await buildImage({
      projectId,
      tag: `smoke${Date.now().toString(36)}`,
      context: path.join(root, 'repo'),
    })
    imageId = image.id
    assert.equal(listImages(projectId).length, 1)

    const container = await createContainer({
      projectId,
      createdBy: 'test',
      image: image.id,
      mode: 'mount',
      mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
      ports: [3000],
      start: false,
    })
    containerId = container.id
    assert.equal(container.status, 'created')
    assert.deepEqual(container.portMappings, [{ containerPort: 3000, hostPort: 41900 }])

    const inspected = await inspectContainer(container.id)
    assert.equal(inspected.exists, true)
    assert.equal(await containerLogs({ containerId: container.id, tail: 10 }), '')

    // scratch 镜像没有 /bin/sh，且容器未启动：执行必然失败，但服务应返回退出码而不是崩溃。
    const executed = await execInContainer({ containerId: container.id, command: 'echo hi' })
    assert.notEqual(executed.code, 0)
    assert.ok(executed.stderr.length > 0)

    assert.equal((await removeContainer(container.id)).status, 'removed')
    containerId = ''
    await removeImage(image.id)
    imageId = ''
    assert.equal(listImages(projectId).length, 0)
  } finally {
    if (containerId !== '') {
      try {
        await removeContainer(containerId)
      } catch {
        // 清理失败不掩盖原错误
      }
    }
    if (imageId !== '') {
      try {
        await removeImage(imageId)
      } catch {
        // 同上
      }
    }
  }
})

test('docker 真机：有本地 alpine 缓存时验证 exec / 日志 / 启停', async (t) => {
  const availability = await detectDocker()
  if (!availability.available) {
    t.skip(`docker 不可用（${availability.error ?? '未知原因'}），跳过真机运行时测试`)
    return
  }
  if (!hasLocalImage('alpine:latest')) {
    t.skip('本机没有 alpine:latest 镜像缓存（离线环境），跳过运行时测试')
    return
  }

  initContainers(store, { homeDir })
  const projectId = 'real2'
  const root = projectRoot(projectId)
  fs.writeFileSync(
    path.join(root, 'repo', 'Dockerfile'),
    'FROM alpine:latest\nCMD ["/bin/sh","-c","echo started; trap \'exit 0\' TERM; sleep 60 & wait"]\n',
  )
  setProjectConfig(projectId, { rootDir: root, portRange: { start: 41910, end: 41919 } })

  let imageId = ''
  let containerId = ''
  try {
    const image = await buildImage({
      projectId,
      tag: `run${Date.now().toString(36)}`,
      context: path.join(root, 'repo'),
    })
    imageId = image.id

    const container = await createContainer({
      projectId,
      createdBy: 'test',
      image: image.id,
      mode: 'mount',
      mounts: [{ source: path.join(root, 'repo'), target: '/workspace' }],
    })
    containerId = container.id
    assert.equal(container.status, 'running')

    const executed = await execInContainer({ containerId: container.id, command: 'echo hi' })
    assert.equal(executed.code, 0)
    assert.equal(executed.stdout.trim(), 'hi')

    // 启动脚本先写一行日志；docker logs 可能稍有延迟，轮询几次。
    let logs = ''
    for (let attempt = 0; attempt < 10 && !logs.includes('started'); attempt += 1) {
      logs = await containerLogs({ containerId: container.id, tail: 20 })
      if (!logs.includes('started')) await new Promise((resolve) => setTimeout(resolve, 200))
    }
    assert.match(logs, /started/)

    assert.equal((await stopContainer(container.id)).status, 'stopped')
    assert.equal((await startContainer(container.id)).status, 'running')
    assert.equal((await removeContainer(container.id)).status, 'removed')
    containerId = ''
    await removeImage(image.id)
    imageId = ''
  } finally {
    if (containerId !== '') {
      try {
        await removeContainer(containerId)
      } catch {
        // 清理失败不掩盖原错误
      }
    }
    if (imageId !== '') {
      try {
        await removeImage(imageId)
      } catch {
        // 同上
      }
    }
  }
})
