import unittest
from tests import test_weixin_alerts as fixture


class WindowDetailsTests(unittest.TestCase):
    setUp = fixture.SidecarTests.setUp
    event = fixture.SidecarTests.event
    def test_exchange_rolling_day_not_mislabeled_exact_twentyfour_hours(self):
        e = self.event('extreme-day', rule_id='extreme-binance_futures-BTCUSDT-24h',
                       market='binance_futures', feed='futures', window='24h0m0s')
        text = self.mod.format_event(e)
        self.assertIn('交易所滚动24小时统计', text)
        self.assertNotIn('滚动窗口 24小时', text)
        self.assertIn('参考时间：', text)

    def test_ordinary_extreme_prefix_keeps_local_rolling_label(self):
        e = self.event('ordinary-prefix', rule_id='extreme-user', window='24h0m0s')
        self.assertIn('滚动窗口 24小时', self.mod.format_event(e))
        self.assertNotIn('交易所滚动24小时统计', self.mod.format_event(e))

    def test_ordinary_window_keeps_rolling_label_and_real_reference_time(self):
        text = self.mod.format_event(self.event())
        self.assertIn('滚动窗口 1小时', text)
        self.assertIn('参考时间：', text)
        self.assertIn('行情时间：', text)


if __name__ == '__main__':
    unittest.main()
