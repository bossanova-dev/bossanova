// The made-up shop's checkout page, before and after the change under review. Drawn here, so no
// picture in the set comes from a real shop.
const arrives =
  '<div class="date"><svg viewBox="0 0 24 24"><path d="M2 6h12v10H2zM14 10h4l4 3v3h-8z"/><circle cx="7" cy="17.5" r="2"/><circle cx="17.5" cy="17.5" r="2"/></svg><div><b>Arrives Friday, 18 December</b><span>Order in the next 4 h 12 min</span></div></div>'

const item = (name, kind, price, art) =>
  `<li><i class="${art}"></i><div><b>${name}</b><span>${kind}</span></div><em>${price}</em></li>`

/** @param {boolean} isAfter @param {string} font */
export const shopHtml = (isAfter, font) => `<!doctype html><meta charset="utf-8"><style>
@font-face{font-family:Inter;src:url("${font}") format("woff2");font-weight:100 900}
*{box-sizing:border-box;margin:0}body{width:390px;height:520px;background:#fff;color:#19171c;font:15px/1.35 Inter,system-ui,sans-serif;padding:26px 24px}
h1{font-size:25px;letter-spacing:-.02em;margin-bottom:16px}ul{list-style:none;padding:0}li{display:flex;gap:14px;align-items:center;padding:10px 0}
li i{width:54px;height:54px;border-radius:12px;background:#f2e6da;position:relative}li i::after{content:"";position:absolute}
.mug::after{left:15px;top:15px;width:20px;height:24px;border-radius:3px 3px 8px 8px;background:#b5603c;box-shadow:7px 0 0 -3px #b5603c}
.tote{background:#dfe9e2!important}.tote::after{left:14px;top:19px;width:26px;height:23px;border-radius:3px;background:#3f7358;box-shadow:0 -7px 0 -5px #3f7358}
li div{flex:1}b{display:block;font-weight:600}span{color:#6e6e73;font-size:13px}em{font-style:normal;font-weight:600}
dl{display:grid;grid-template-columns:1fr auto;gap:7px;border-top:1px solid #e5e4e7;margin-top:10px;padding-top:14px;color:#6e6e73}dd{margin:0}
.total{color:#19171c;font-weight:700;font-size:18px}
.date{display:flex;gap:12px;align-items:center;background:#e7f3ec;border-radius:12px;padding:11px 14px;margin-top:16px}.date svg{width:26px;fill:#0e8254}.date span{color:#40614f}
button{width:100%;margin-top:16px;border:0;border-radius:12px;background:#1a6fe6;color:#fff;font:600 17px Inter,system-ui,sans-serif;padding:15px}
</style><h1>Your order</h1><ul>${item('Stoneware mug', 'Set of 2, sand', '$38.00', 'mug')}${item('Canvas tote', 'Forest', '$24.00', 'tote')}</ul>
<dl><dt>Subtotal</dt><dd>$62.00</dd><dt>Shipping</dt><dd>$6.00</dd><dt class="total">Total</dt><dd class="total">$68.00</dd></dl>${isAfter ? arrives : ''}<button>Pay $68.00</button>`
