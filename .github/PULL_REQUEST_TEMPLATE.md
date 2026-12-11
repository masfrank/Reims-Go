## 变更说明

- 用户可观察的行为变化
- 变更位置与责任仓库，附上游证据（仓库、commit、文件及行号；纯本仓改动可填无）
- 跨仓依赖：关联 PR、合并顺序与运行时要求（无跨仓依赖可填无）
- 旧版或缺失运行时下的兼容与降级表现（不涉及运行时可填不适用）

## 模型与编程工具申报

<!-- 请逐行填写参与代码编写的实际模型与编程工具，不要放在代码块或 HTML 注释内。
模型格式：model: 提供方/模型名称（例如 model: deepseek/deepseek-R1 或 model: google/Gemini 4 Neon）
编程工具格式：tool: 名称（例如 tool: Cursor、tool: Claude Code、tool: WorkBuddy、tool: 豆包；兼容旧的 agent: 写法） -->

## 验证记录

- 已通过的测试命令与实测运行时版本
- 尚未覆盖的真机或硬件组合（请标明「待验证」及影响范围）

## 合并前核对

- [ ] 改动归属清晰，跨仓实现已按职责拆分并附上游源码或提交依据
- [ ] 涉及默认值、配置迁移或插件行为时，已验证已有用户升级兼容性（不静默覆盖既有配置、DNS/DoH/代理或插件启停状态）
- [ ] `node scripts/debug/check.mjs`、`node scripts/changelog.mjs check` 与 `node scripts/test.mjs ci` 通过
- [ ] 面向用户或集成方的变化已写入 `.github/changes/<slug>.json`（纯内部重构无需添加）
