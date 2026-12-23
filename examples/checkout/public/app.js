// Browser side of the example (kemypay.js). Uses only the PUBLISHABLE key and the session's client_secret,
// both sent by main.go. The secret key never leaves the server.
//
// It shows, in a few lines each:
//   - payment methods: crypto AND mobile money by default, or only one (chosen by the server, enforced by KemyPay);
//   - language: the `locale` option of kemypay.js (38 languages), right-to-left for Arabic and Hebrew;
//   - crypto: network and crypto, exact amount, address, QR code, memo, live status;
//   - mobile money: country, operator, total, phone number, approval on the phone, failure and retry;
//   - the hosted page: redirectToCheckout, in the same language.
(async function () {
  /** "1.000000" -> "1", "0.500000" -> "0.5": amounts are decimal strings, never floats. */
  const trimZeros = (v) => (String(v).includes('.') ? String(v).replace(/0+$/, '').replace(/\.$/, '') : String(v));
  const $ = (id) => document.getElementById(id);
  const status = (text, kind) => {
    $('status').textContent = text;
    $('status').className = kind || '';
  };

  // The 38 languages of the KemyPay payment pages (same list as KemyPay.LOCALES in the npm package).
  const LANGUAGES = {
    en: 'English', fr: 'Français', ar: 'العربية', be: 'Беларуская', bg: 'Български', bn: 'বাংলা', cs: 'Čeština',
    da: 'Dansk', de: 'Deutsch', el: 'Ελληνικά', es: 'Español', et: 'Eesti', fi: 'Suomi', fil: 'Filipino', he: 'עברית',
    hi: 'हिन्दी', hu: 'Magyar', id: 'Bahasa Indonesia', it: 'Italiano', ja: '日本語', ko: '한국어', lt: 'Lietuvių',
    lv: 'Latviešu', nb: 'Norsk bokmål', nl: 'Nederlands', pl: 'Polski', pt: 'Português', ro: 'Română', ru: 'Русский',
    sk: 'Slovenčina', sl: 'Slovenščina', sv: 'Svenska', sw: 'Kiswahili', th: 'ไทย', tr: 'Türkçe', uk: 'Українська',
    vi: 'Tiếng Việt', zh: '中文',
  };
  const RTL = ['ar', 'he'];

  const config = await (await fetch('/api/config')).json();

  // One kemypay.js client per language: `locale` translates country names and messages, and opens the hosted page
  // in the same language. Without it, kemypay.js uses the browser language (else English).
  let kemypay = null;
  function makeClient() {
    const locale = $('opt-locale').value || undefined;
    kemypay = KemyPay(config.publishableKey, { apiBase: config.apiBase, locale });
    document.documentElement.dir = locale && RTL.includes(locale) ? 'rtl' : 'ltr';
  }

  for (const currency of Object.keys(config.prices)) $('opt-currency').add(new Option(currency, currency));
  $('opt-currency').value = config.product.currency;
  for (const [code, name] of Object.entries(LANGUAGES)) $('opt-locale').add(new Option(`${name} (${code})`, code));

  $('product').textContent = config.product.name;
  const showPrice = () => {
    const currency = $('opt-currency').value;
    $('amount').textContent = `${config.prices[currency]} ${currency}`;
  };
  showPrice();
  makeClient();

  let checkout = null; // { order, client_secret, url, expires_at }
  let session = null; // what the browser may see of the session
  let poll = null; // AbortController of the running follow-up

  // A new choice of currency, methods or language needs a new session (and, for the language, a new client).
  function resetCheckout() {
    poll?.abort();
    checkout = null;
    session = null;
    $('pay').hidden = true;
    $('start').disabled = false;
    $('crypto-payment').hidden = true;
    $('crypto-choice').innerHTML = '';
    $('mm-country').innerHTML = '';
    status('');
  }
  $('opt-currency').addEventListener('change', () => { showPrice(); resetCheckout(); });
  $('opt-methods').addEventListener('change', resetCheckout);
  $('opt-locale').addEventListener('change', () => { makeClient(); resetCheckout(); });

  async function createCheckout() {
    const methods = $('opt-methods').value;
    const res = await fetch('/api/checkout', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      // Only choices go to the server. The amount is set by the server, never by the browser.
      body: JSON.stringify({ currency: $('opt-currency').value, ...(methods ? { methods: [methods] } : {}) }),
    });
    const body = await res.json();
    if (!res.ok) throw new Error(body.error || 'Could not create the payment session.');
    return body;
  }

  function explain(error) {
    if (!(error instanceof KemyPay.KemyPayError)) return error.message;
    switch (error.code) {
      case 'PAYMENT_SESSION_CLOSED':
        if (error.details?.reason === 'money_received') return 'Your payment has arrived: the crypto can no longer be changed.';
        return 'This payment session is closed (paid, expired or cancelled). Click "Pay now" to start again.';
      case 'ORIGIN_NOT_ALLOWED':
      case 'NO_ALLOWED_DOMAIN':
        return 'This website is not in the allowed domains of the publishable key (Developers → API keys).';
      case 'VALIDATION_ERROR':
        return Object.values(error.fieldErrors).join(' ') || error.message;
      case 'CRYPTO_NOT_ENABLED':
        return 'Crypto payments are not open for this shop yet. Please pay by mobile money.';
      case 'RATE_LIMIT_EXCEEDED':
        return `Too many attempts. Try again in ${error.retryAfter ?? 'a few'} seconds.`;
      case 'NETWORK_ERROR':
      case 'TIMEOUT':
        return 'Connection problem. Check your connection and try again.';
      default:
        return `${error.message} (${error.code}${error.requestId ? `, request ${error.requestId}` : ''})`;
    }
  }

  // Follows the session until it is paid, expired or cancelled (or a mobile money attempt fails).
  async function follow() {
    poll?.abort();
    poll = new AbortController();
    try {
      const final = await kemypay.pollSession(checkout.client_secret, {
        signal: poll.signal,
        onUpdate: (s) => {
          // Crypto: the transfer is visible as soon as the network sees it, before the session is marked paid
          const crypto = s.payment.crypto;
          if (crypto && ['seen', 'accepted'].includes(crypto.status)) {
            status(`Payment seen on the ${crypto.network} network. Confirming…`, 'pending');
          } else if (crypto && crypto.status === 'wrong_amount_waiting') {
            status('Part of the amount arrived. Send the rest to the same address before the deadline.', 'pending');
          } else if (crypto && crypto.status === 'under_review') {
            status('Payment received, being verified…', 'pending');
          } else if (crypto && ['paid', 'paid_over', 'paid_late', 'wrong_amount'].includes(crypto.status)) {
            status('Payment received. Finishing…', 'ok');
          } else if (s.payment.method === 'mobile_money' && s.payment.status === 'pending') {
            status('Approve the payment on your phone…', 'pending');
          }
        },
      });
      if (final.status === 'completed' || final.payment.status === 'completed') {
        status('Payment received. Confirming your order…', 'ok');
        // The thank-you page asks OUR server, which trusts only the webhook and the API.
        window.location.href = `/thanks.html?order=${encodeURIComponent(checkout.order)}`;
      } else if (final.payment.status === 'failed') {
        // Mobile money failed: the session stays open, the customer can try again (or pay in crypto).
        status(`Payment failed: ${final.payment.failure_reason || 'please try again.'}`, 'error');
      } else {
        status(`This payment session is ${final.status}. Click "Pay now" to start again.`, 'error');
        $('start').disabled = false;
      }
    } catch (error) {
      if (error.code !== 'ABORTED') status(explain(error), 'error');
    }
  }

  // ── Crypto (worldwide) ──
  async function loadCrypto() {
    const options = await kemypay.getCryptoOptions(checkout.client_secret);
    $('crypto-choice').innerHTML = '';
    for (const network of options.networks) {
      const group = document.createElement('optgroup');
      group.label = network.name;
      for (const c of network.cryptos) {
        group.append(new Option(`${c.currency} on ${network.name} (network fee ${trimZeros(c.network_fee)} ${c.currency})`, `${c.currency}:${network.network}`));
      }
      $('crypto-choice').append(group);
    }
    // A crypto payment already opened (page reloaded): show the same address again and keep following it.
    if (options.payment) {
      showCrypto(options.payment);
      follow();
    }
  }
  function showCrypto(payment) {
    $('crypto-payment').hidden = false;
    $('crypto-qr').src = payment.qr; // SVG data URI
    $('crypto-amount').textContent = `${trimZeros(payment.amount)} ${payment.currency} (${payment.network})`; // network fee included
    $('crypto-address').textContent = payment.address;
    $('crypto-memo-row').hidden = !payment.memo; // REQUIRED when present (TON): always show it
    $('crypto-memo').textContent = payment.memo || '';
    $('crypto-expires').textContent = new Date(payment.expires_at).toLocaleTimeString();
    $('crypto-wallet').hidden = !payment.pay_uri;
    if (payment.pay_uri) $('crypto-wallet').href = payment.pay_uri;
  }
  $('crypto-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const [currency, network] = $('crypto-choice').value.split(':');
    try {
      showCrypto(await kemypay.payWithCrypto(checkout.client_secret, { currency, network }));
      status('Send the exact amount. This page updates by itself.', 'pending');
      follow();
    } catch (error) {
      status(explain(error), 'error');
    }
  });

  // ── Mobile money ──
  let countries = [];
  function fillOperators() {
    const country = countries.find((c) => c.code === $('mm-country').value);
    $('mm-operator').innerHTML = '';
    for (const op of country ? country.operators : []) {
      $('mm-operator').add(new Option(op.name, op.code));
    }
    showTotal();
  }
  function showTotal() {
    const country = countries.find((c) => c.code === $('mm-country').value);
    const op = country?.operators.find((o) => o.code === $('mm-operator').value);
    $('mm-total').textContent = op?.total ? `You pay ${op.total} ${session.currency}` : '';
    $('mm-phone').placeholder = country ? `+${country.dial_code} …` : '';
  }
  $('mm-country').addEventListener('change', fillOperators);
  $('mm-operator').addEventListener('change', showTotal);

  $('mm-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    status('Sending the request to your phone…', 'pending');
    try {
      // Never retried automatically by kemypay.js: a retry would send a second request to the phone.
      await kemypay.payWithMobileMoney(checkout.client_secret, {
        country: $('mm-country').value,
        operator: $('mm-operator').value,
        phone: $('mm-phone').value,
      });
      status('Approve the payment on your phone.', 'pending');
      follow();
    } catch (error) {
      status(explain(error), 'error');
    }
  });

  // ── Tabs: only the methods the session allows ──
  function selectTab(crypto) {
    $('tab-crypto').setAttribute('aria-selected', String(crypto));
    $('tab-mm').setAttribute('aria-selected', String(!crypto));
    $('crypto-form').hidden = !crypto;
    $('mm-form').hidden = crypto;
    if (crypto && !$('crypto-choice').options.length) loadCrypto().catch((e) => status(explain(e), 'error'));
  }
  $('tab-crypto').addEventListener('click', () => selectTab(true));
  $('tab-mm').addEventListener('click', () => selectTab(false));

  // ── Start ──
  $('start').addEventListener('click', async () => {
    $('start').disabled = true;
    status('Preparing the payment…');
    try {
      checkout = await createCheckout();
      session = await kemypay.retrieveSession(checkout.client_secret);
      $('merchant').textContent = session.merchant.name;

      const crypto = session.methods.includes('crypto');
      const mobileMoney = session.methods.includes('mobile_money');
      countries = session.mobile_money ? session.mobile_money.countries : []; // names in the chosen language
      $('mm-country').innerHTML = '';
      for (const c of countries) $('mm-country').add(new Option(c.name, c.code));
      fillOperators();

      $('tab-crypto').hidden = !crypto;
      $('tab-mm').hidden = !mobileMoney;
      $('pay').hidden = false;
      // Global currencies (USD, EUR): crypto first. A local mobile money currency (XAF…): mobile money first.
      const cryptoFirst = crypto && (!mobileMoney || ['USD', 'EUR'].includes(session.currency));
      selectTab(cryptoFirst);
      status('');
    } catch (error) {
      $('start').disabled = false;
      status(explain(error), 'error');
    }
  });

  $('hosted').addEventListener('click', async (event) => {
    event.preventDefault();
    try {
      checkout = checkout || (await createCheckout());
      // The client_secret is enough: kemypay.js reads the hosted page of the session (only KemyPay pages are
      // followed) and adds &lang= when a language is chosen. The page shows only the allowed methods.
      await kemypay.redirectToCheckout({ clientSecret: checkout.client_secret });
    } catch (error) {
      status(explain(error), 'error');
    }
  });
})();
