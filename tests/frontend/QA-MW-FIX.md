# 自选警报回归

`mw-regression.test.cjs` 验证以下行为。

- 股票报价价差过宽时暂停评估，显示买卖价差，不沿用上轮涨跌幅。价差回落后需等待新一轮评估。
- 历史记录显示滚动窗口、实际参考时间、最近 50 条样本范围和通知投递状态。
- 编辑模板期间保留未确认输入，包括临时关闭、Esc 退出和取消全局重新加载。删除最后一个模板后，选择器保持为空。

`playwright-mw.cjs` 使用模拟行情，在 320、390、768、1280 像素宽度和 100%、200% 文字大小下，检查自选观察、展开历史、警报模板和连接设置。浏览器验收产物位于本地忽略的 `tests/frontend/evidence-mw/`。

```sh
node --test tests/frontend/ui.test.cjs tests/frontend/mw-regression.test.cjs
node --test tests/frontend/playwright-mw.cjs
```
