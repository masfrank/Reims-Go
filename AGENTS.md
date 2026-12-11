# AGENTS.md

可由编译、类型、静态检查与测试强制的规则不再赘述，以 `node scripts/test.mjs --help`、`node scripts/debug/check.mjs` 与 `go test ./internal/archtest` 为准。

1. 提权开启系统虚拟化、重启 Windows、执行客体图形安装向导、向上游提 PR、晋升 `stable` 运行时须由人确认；未经真机实测的结论须标明「待验证」。
2. 便携运行时、镜像与虚拟磁盘只存用户数据目录；临时脚本与运行产物只写 `.debug/`，禁止命令行内联多行脚本。
3. 跨仓改动按归属拆分（客户端归本仓，显卡/QEMU/运行时打包归对应运行时仓库）；依赖新运行时能力必须探测能力并在旧版或缺失运行时下干净降级。
4. 涉及默认配置、迁移、DNS/DoH/代理或插件启停时，必须区分全新安装与已有用户升级，禁止静默覆盖既有用户选择。
5. 面向用户或集成方的变化写入 `.github/changes/<slug>.json`；新 PR 按 [PR 模板](.github/PULL_REQUEST_TEMPLATE.md) 如实申报模型与工具。
