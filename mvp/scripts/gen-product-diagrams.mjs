// 生成产品定义用图（SVG）。
import fs from 'node:fs'
import path from 'node:path'
const OUT = path.resolve(import.meta.dirname, '..', 'product', 'diagrams')
const FONT = `-apple-system,BlinkMacSystemFont,'PingFang SC','Hiragino Sans GB','Microsoft YaHei',sans-serif`
const C = { bg:'#f6f7f9', ink:'#1f2937', muted:'#64748b', line:'#94a3b8', blue:'#e8f0fe', blueLine:'#7ba3e8', green:'#e9f7ef', greenLine:'#7cc39a', amber:'#fff6e5', amberLine:'#e8b86d', purple:'#f3ecff', purpleLine:'#b79ae8', gray:'#eef1f5', grayLine:'#c2cad6', white:'#fff' }
const esc = (s) => String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;')
const text = (x,y,s,{size=15,weight=400,fill=C.ink,anchor='start'}={}) => `<text x="${x}" y="${y}" font-family="${FONT}" font-size="${size}" font-weight="${weight}" fill="${fill}" text-anchor="${anchor}">${esc(s)}</text>`
const rect = (x,y,w,h,fill,stroke,rx=10) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${rx}" fill="${fill}" stroke="${stroke}" stroke-width="1.4"/>`
const box = ({x,y,w,h,title,lines=[],fill=C.white,stroke=C.grayLine,size=16}) => rect(x,y,w,h,fill,stroke)+text(x+14,y+26,title,{size,weight:650})+lines.map((l,i)=>text(x+14,y+49+i*20,l,{size:13,fill:C.muted})).join('')
const arrow = (x1,y1,x2,y2,label='') => {
  const mx=(x1+x2)/2,my=(y1+y2)/2
  return `<line x1="${x1}" y1="${y1}" x2="${x2}" y2="${y2}" stroke="${C.line}" stroke-width="1.6" marker-end="url(#a)"/>${label?text(mx,my-8,label,{size:11,fill:C.muted,anchor:'middle'}):''}`
}
const svg = (w,h,title,sub,body) => `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}"><defs><marker id="a" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L10,5 L0,10 z" fill="${C.line}"/></marker></defs><rect width="100%" height="100%" fill="${C.bg}"/>${text(40,52,title,{size:24,weight:700})}${sub?text(40,78,sub,{size:14,fill:C.muted}):''}${body}</svg>`

// 1. 产品界面地图（leader + 房间）
{
  const p = []
  p.push(box({ x: 40, y: 130, w: 240, h: 82, title: 'Leader（默认）', lines: ['按 leader 组织'], fill: C.amber, stroke: C.amberLine }))
  p.push(box({ x: 40, y: 250, w: 240, h: 82, title: '项目', lines: ['项目 / 需求 / 知识库'], fill: C.green, stroke: C.greenLine }))
  p.push(box({ x: 40, y: 370, w: 240, h: 82, title: '设置', lines: ['访问 / runtime / 外观'], fill: C.gray, stroke: C.grayLine }))
  p.push(rect(320, 110, 1180, 590, '#fbfcfe', '#d5dce6', 16))
  p.push(text(340, 142, 'Leader 页：leader 列表 + 房间', { size: 18, weight: 700 }))
  // leader list
  p.push(box({ x: 345, y: 165, w: 270, h: 500, title: 'leader 列表', lines: [], fill: C.white, stroke: C.grayLine }))
  const rows = [
    ['林 leader', '会议', '20 分钟', C.amberLine],
    ['周 leader', '审批', '1 小时', C.purpleLine],
    ['陈 leader', '验收', '2 小时', C.greenLine],
    ['赵 leader', '知会', '仅知会', C.grayLine],
  ]
  rows.forEach(([name, type, wait, line], i) => {
    const y = 205 + i * 108
    p.push(rect(360, y, 240, 92, C.white, i === 0 ? line : C.line, 10))
    p.push(text(374, y + 26, name, { size: 14, weight: 650 }))
    p.push(text(374, y + 48, type, { size: 12, fill: C.muted }))
    p.push(text(374, y + 70, wait, { size: 11, fill: C.muted }))
  })
  // room panel
  p.push(box({ x: 635, y: 165, w: 840, h: 500, title: '房间（直聊 / 会议 / 验收）', lines: [], fill: C.white, stroke: C.grayLine }))
  p.push(box({ x: 655, y: 205, w: 500, h: 52, title: '林 leader · DSH · 忙碌', lines: [], fill: C.surface || C.white, stroke: C.line, size: 14 }))
  p.push(box({ x: 1170, y: 205, w: 280, h: 52, title: '直聊 / 会议* / 验收', lines: [], fill: C.blue, stroke: C.blueLine, size: 13 }))
  p.push(box({ x: 655, y: 272, w: 790, h: 150, title: '房间上下文卡', lines: ['会议：议题 / 议程 / 需要你定 + 结束会议', '验收：摘要 / 证据 / 通过或打回', '直聊：审批卡 / 知会'], fill: C.amber, stroke: C.amberLine, size: 14 }))
  p.push(box({ x: 655, y: 438, w: 790, h: 150, title: '聊天时间线 + 输入框', lines: ['所有房间共用同一套聊天界面', 'leader / niuma / boss 消息'], fill: C.blue, stroke: C.blueLine, size: 14 }))
  p.push(arrow(280, 171, 320, 171, '进入'))
  p.push(arrow(280, 291, 320, 291, '项目'))
  p.push(arrow(280, 411, 320, 411, '设置'))
  p.push(text(340, 705, '核心对象是 leader；交互载体是房间。待办不是独立页面，会议/验收也是聊天室。', { size: 13, fill: C.muted }))
  fs.writeFileSync(path.join(OUT, 'product-map.svg'), svg(1540, 740, '产品界面地图（房间化）', '一级入口：Leader / 项目 / 设置；leader 列表 + 房间', p.join('')))
}

// 2. 安装与访问流程
{
  const p=[]
  const steps=[
    ['1. 安装','下载单二进制\nmacOS / Linux','gray'],
    ['2. 启动','agent-groups start\n打印访问 URL','blue'],
    ['3. 首次访问','URL 带 token\n存 sessionStorage','green'],
    ['4. Setup','检测 runtime\n建项目 / leader','amber'],
    ['5. 使用','待办 / 直聊 / 验收','green'],
  ]
  steps.forEach(([title,desc,color],i)=>{
    const x=60+i*290
    const fill={gray:C.gray,blue:C.blue,green:C.green,amber:C.amber}[color]
    const line={gray:C.grayLine,blue:C.blueLine,green:C.greenLine,amber:C.amberLine}[color]
    p.push(box({x,y:140,w:250,h:110,title,lines:desc.split('\n'),fill,stroke:line}))
    if(i<steps.length-1) p.push(arrow(x+250,195,x+290,195,''))
  })
  p.push(rect(60,320,1400,170,'#fbfcfe','#d5dce6',14))
  p.push(text(80,352,'访问与 token',{size:18,weight:700}))
  p.push(box({x:90,y:375,w:310,h:90,title:'首次 URL',lines:['?token=<TOKEN>'],fill:C.blue,stroke:C.blueLine}))
  p.push(box({x:450,y:375,w:310,h:90,title:'前端',lines:['存 sessionStorage',"history.replaceState 去掉 token"],fill:C.green,stroke:C.greenLine}))
  p.push(box({x:810,y:375,w:310,h:90,title:'设置页',lines:['复制访问链接', '刷新 token（旧链接失效）'],fill:C.amber,stroke:C.amberLine}))
  p.push(box({x:1170,y:375,w:280,h:90,title:'丢失链接',lines:['用户自行保存 URL', 'CLI 可重新打印（待定）'],fill:C.gray,stroke:C.grayLine}))
  p.push(arrow(400,420,450,420,''))
  p.push(arrow(760,420,810,420,''))
  p.push(arrow(1120,420,1170,420,''))
  p.push(text(60,550,'部署：默认 127.0.0.1；服务器模式由用户自行反代/HTTPS；产品不做账号体系。',{size:14,fill:C.muted}))
  fs.writeFileSync(path.join(OUT,'access-flow.svg'), svg(1540,620,'安装与访问流程','单二进制 → CLI 启动 → 带 token 的 URL → Web 使用',p.join('')))
}

// 3. runtime 与部署
{
  const p=[]
  p.push(rect(40,120,720,330,'#fbfcfe','#d5dce6',14))
  p.push(text(60,152,'本地模式（默认）',{size:20,weight:700}))
  p.push(box({x:70,y:180,w:300,h:90,title:'浏览器',lines:['localhost'],fill:C.blue,stroke:C.blueLine}))
  p.push(box({x:410,y:180,w:300,h:90,title:'agent-groups',lines:['127.0.0.1:4517','~/.agent-groups'],fill:C.green,stroke:C.greenLine}))
  p.push(box({x:70,y:310,w:640,h:100,title:'本机 runtime（用户自行安装/登录）',lines:['DSH / Codex / Claude Code / Pi'],fill:C.amber,stroke:C.amberLine}))
  p.push(arrow(370,225,410,225,''))
  p.push(arrow(560,270,390,310,'启动 agent'))
  p.push(rect(800,120,700,330,'#fbfcfe','#d5dce6',14))
  p.push(text(820,152,'服务器模式',{size:20,weight:700}))
  p.push(box({x:830,y:180,w:280,h:90,title:'浏览器',lines:['你的域名'],fill:C.blue,stroke:C.blueLine}))
  p.push(box({x:1150,y:180,w:300,h:90,title:'agent-groups',lines:['监听地址可配','~/.agent-groups'],fill:C.green,stroke:C.greenLine}))
  p.push(box({x:830,y:310,w:620,h:100,title:'用户自己负责',lines:['HTTPS / 反代 / 防火墙；runtime 安装登录'],fill:C.gray,stroke:C.grayLine}))
  p.push(arrow(1110,225,1150,225,'反代'))
  p.push(text(40,500,'产品只提供：二进制、token、runtime 检测与接入；不提供账号、证书、托管。',{size:14,fill:C.muted}))
  fs.writeFileSync(path.join(OUT,'deployment.svg'), svg(1540,540,'部署形态与 runtime','本地模式 / 服务器模式；agent runtime 由用户准备',p.join('')))
}
console.log('product diagrams generated')
