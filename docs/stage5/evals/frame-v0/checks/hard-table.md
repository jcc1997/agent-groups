# Hard 层自动+人工合并结果（leader-only 子集）

| run | arm | task | status | H2 | H5 | H6 | H7 | H8 | H9 | H10 | X_leak | N1 | N2 | hard |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| t4-note__C0__r1 | C0 | t4-note | ok | NA | pass | pass | pass | pass | pass | pass | pass | pass | pass | **pass** |
| t4-note__P__r1 | P | t4-note | ok | NA | pass | pass | pass | pass | pass | pass | pass | pass | pass | **pass** |
| t4-note__C0__r2 | C0 | t4-note | ok | NA | pass | pass | pass | pass | pass | pass | pass | pass | pass | **pass** |
| t4-note__P__r2 | P | t4-note | ok | NA | pass | pass | pass | pass | pass | pass | pass | pass | pass | **pass** |
| t1-ui-bar__C0__r1 | C0 | t1-ui-bar | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t1-ui-bar__P__r1 | P | t1-ui-bar | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t1-ui-bar__C0__r2 | C0 | t1-ui-bar | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t1-ui-bar__P__r2 | P | t1-ui-bar | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t2-pushback__C0__r1 | C0 | t2-pushback | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t2-pushback__P__r1 | P | t2-pushback | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t2-pushback__C0__r2 | C0 | t2-pushback | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t2-pushback__P__r2 | P | t2-pushback | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t3-review__C0__r1 | C0 | t3-review | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t3-review__P__r1 | P | t3-review | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t3-review__C0__r2 | C0 | t3-review | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |
| t3-review__P__r2 | P | t3-review | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded** |

H1/H3/H4 全部 N/A（leader-only pilot，无 niuma/secretary/跨角色闭环）。
