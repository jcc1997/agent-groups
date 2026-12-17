# requirement-design

**目标：** 把需求定义到可验收、可拆解、可关闭。

- 需求必须有唯一验收口径（acceptance）、目标（goal）与约束（constraints）。
- 任务拆到可独立验证的粒度；任务依赖用 depends_on 表达。
- 需求关闭只能通过验收；打回后按 boss 结论返工并重新提交验收。
