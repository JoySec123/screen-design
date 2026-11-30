# Photonicat 2 Screen Design

光影猫二代 172×320 小屏的布局、配色主题和渲染检查工具。主题可与 `pcat-manager-web` 的小屏高级主题功能及 `photonicat2_mini_display` 配合使用。

## 内容

- `styles/`：Claude、Codex、Matrix、Acid、HUD、Synthwave、Neon 等主题配置。
- `preview/` 和 `preview.png`：主题预览图。
- `tools/`：主题生成脚本、测试数据及 Go 渲染器源码。
- `user_config.json`：基础布局配置。

## 渲染检查

安装 Go 和 Python 3，准备 `photonicat2_mini_display` 的字体与 SVG 资源，然后运行：

```bash
P2_ROOT=/path/to/photonicat2_mini_display \
  bash tools/check.sh claude-dark=styles/claude-dark/user_config.json
```

`tools/check.sh` 会使用 typical、edge、worst、spare 四组数据渲染主题，并输出文字溢出、元素重叠和缺字等检查结果。worst/edge 是极端压力数据，出现提示不一定代表现实数据下存在显示问题。

## License

GNU General Public License v3 (GPL-3.0-only)，见 [LICENSE](LICENSE)。
