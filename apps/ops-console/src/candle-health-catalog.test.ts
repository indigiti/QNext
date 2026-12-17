import { describe, expect, it } from 'vitest';
import { supportsFiveSecondHealth } from './candle-health-catalog';

describe('universal candle health eligibility', () => {
  it('accepts registered streaming markets independently of asset or exchange', () => {
    expect(supportsFiveSecondHealth({instrument_id: 'OKX:XAU-USDT-SWAP', ticker: 'XAU-USDT-SWAP', type: 'commodity', data_mode: 'stream'})).toBe(true);
    expect(supportsFiveSecondHealth({instrument_id: 'FUTURE:ABC', ticker: 'ABC', type: 'equity', data_mode: 'stream'})).toBe(true);
  });
  it('keeps legacy indices and rejects minute-only feeds', () => {
    expect(supportsFiveSecondHealth({instrument_id: 'NSE:NIFTY50', ticker: 'NIFTY', type: 'index'})).toBe(true);
    expect(supportsFiveSecondHealth({instrument_id: 'QNEXT:NIFTY-SYN+', ticker: 'NIFTY-SYN+', synthetic: true})).toBe(true);
    expect(supportsFiveSecondHealth({instrument_id: 'FUTURE:ABC', ticker: 'ABC', type: 'index', data_mode: 'minute'})).toBe(false);
  });
});
