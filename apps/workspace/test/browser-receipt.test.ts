import { expect, it } from 'vitest';
import { parseBrowserReceipt } from '../../shared/browser-receipt';
it('accepts only fresh same-instrument and timeframe local callback evidence',()=>{
  const now=1800000000000;
  const receipt={instrument_id:'QNEXT:NIFTY-SYN+',timeframe:'5s',at_ms:now-100,open_ms:now-5000,dispatch_us:10};
  const raw=JSON.stringify(receipt);
  expect(parseBrowserReceipt(raw,receipt.instrument_id,'5s',now)).toEqual(receipt);
  expect(parseBrowserReceipt(raw,'NSE:NIFTY50','5s',now)).toBeUndefined();
  expect(parseBrowserReceipt(raw,receipt.instrument_id,'1m',now)).toBeUndefined();
  expect(parseBrowserReceipt(raw,receipt.instrument_id,'5s',now+31000)).toBeUndefined();
  expect(parseBrowserReceipt(JSON.stringify({...receipt,dispatch_us:-1}),receipt.instrument_id,'5s',now)).toBeUndefined();
  expect(parseBrowserReceipt(JSON.stringify({...receipt,at_ms:now+2000}),receipt.instrument_id,'5s',now)).toBeUndefined();
  expect(parseBrowserReceipt('null',receipt.instrument_id,'5s',now)).toBeUndefined();
});
