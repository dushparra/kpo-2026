const MAX_AMOUNT = 9_000_000_000_000_000n;
const MAX_USER_ID = 18_446_744_073_709_551_615n;

export function parseAmount(raw) {
  const value = raw.trim().replace(/[ \u00a0\u202f]/g, "");
  if (!/^\d+(?:[.,]\d{1,2})?$/.test(value)) {
    throw new Error(
      "Укажите сумму в рублях, например 500,50. Не больше двух знаков после запятой.",
    );
  }
  const [rubles, kopecks = ""] = value.replace(",", ".").split(".");
  const amount = BigInt(rubles) * 100n + BigInt(kopecks.padEnd(2, "0"));
  if (amount < 1n || amount > MAX_AMOUNT) {
    throw new Error("Сумма должна быть от 0,01 до 90 000 000 000 000 рублей.");
  }
  return Number(amount);
}

export function normalizeUser(raw) {
  const value = raw.trim();
  if (
    !/^\d{1,20}$/.test(value) ||
    BigInt(value) < 1n ||
    BigInt(value) > MAX_USER_ID
  ) {
    throw new Error(
      "ID пользователя — целое число от 1 до 18446744073709551615.",
    );
  }
  return BigInt(value).toString();
}

export function formatMoney(kopecks) {
  // Format the integer parts separately so very large balances keep their cents.
  const amount = BigInt(kopecks);
  return `${(amount / 100n).toLocaleString("ru-RU")},${(amount % 100n).toString().padStart(2, "0")} ₽`;
}

if (typeof document !== "undefined") start();

function start() {
  const $ = (id) => document.getElementById(id);
  const userForm = $("user-form");
  const topupForm = $("topup-form");
  const orderForm = $("order-form");
  const pending = new Map();
  let user = "";
  let generation = 0;
  let controller;
  let refreshing = false;
  let mutating = false;
  let hasAccount = null;
  let ordersSnapshot = "";

  function notice(message = "", error = false) {
    $("notice").hidden = !message;
    $("notice").textContent = message;
    $("notice").classList.toggle("error", error);
  }

  function storageGet(key) {
    try {
      return sessionStorage.getItem(key);
    } catch {
      return null;
    }
  }

  function storageSet(key, value) {
    try {
      if (value === null) sessionStorage.removeItem(key);
      else sessionStorage.setItem(key, value);
    } catch {
      /* The page also works when browser storage is disabled. */
    }
  }

  function operationKey(kind) {
    return `vyshmarket.${user}.${kind}`;
  }

  function loadOperation(kind) {
    const key = operationKey(kind);
    if (pending.has(key)) return pending.get(key);
    try {
      const saved = JSON.parse(storageGet(key));
      if (
        saved &&
        /^[a-zA-Z0-9_-]{1,128}$/.test(saved.key) &&
        Number.isSafeInteger(saved.body?.amount) &&
        saved.body.amount > 0 &&
        saved.body.amount <= Number(MAX_AMOUNT) &&
        (kind === "topup" || typeof saved.body.description === "string")
      ) {
        pending.set(key, saved);
        return saved;
      }
    } catch {
      /* Ignore incomplete browser state. */
    }
    return null;
  }

  function saveOperation(kind, operation) {
    const key = operationKey(kind);
    if (operation) pending.set(key, operation);
    else pending.delete(key);
    storageSet(key, operation ? JSON.stringify(operation) : null);
  }

  function controls() {
    const topup = loadOperation("topup");
    const order = loadOperation("order");
    $("create-account").hidden = hasAccount !== false;
    $("create-account").disabled = mutating;
    topupForm.hidden = hasAccount !== true && !topup;
    $("topup-amount").disabled = mutating || !!topup;
    $("order-amount").disabled = mutating || !!order;
    $("order-description").disabled = mutating || !!order;
    topupForm.querySelector("button").disabled =
      mutating || (hasAccount !== true && !topup);
    orderForm.querySelector("button").disabled = mutating;
    topupForm.querySelector("button").textContent = topup
      ? "Повторить пополнение"
      : "Пополнить счёт ＋";
    orderForm.querySelector("button").textContent = order
      ? "Повторить запрос заказа"
      : "Создать заказ →";
  }

  async function request(path, { method = "GET", body, key } = {}) {
    const timeout = new AbortController();
    const signal = AbortSignal.any([controller.signal, timeout.signal]);
    const timer = setTimeout(() => timeout.abort(), 12000);
    try {
      const response = await fetch(path, {
        method,
        signal,
        cache: "no-store",
        headers: {
          "X-User-ID": user,
          ...(body ? { "Content-Type": "application/json" } : {}),
          ...(key ? { "Idempotency-Key": key } : {}),
        },
        body: body ? JSON.stringify(body) : undefined,
      });
      const data = await response.json();
      if (!response.ok) {
        const error = new Error(
          data.message || `Ошибка запроса (${response.status}).`,
        );
        error.status = response.status;
        throw error;
      }
      return data;
    } finally {
      clearTimeout(timer);
    }
  }

  function explain(error) {
    return error.status
      ? error.message
      : "Сервис не ответил. Проверьте соединение и попробуйте ещё раз.";
  }

  function element(tag, className, text) {
    const node = document.createElement(tag);
    node.className = className;
    node.textContent = text;
    return node;
  }

  function renderOrders(orders) {
    const snapshot = JSON.stringify(orders);
    if (snapshot === ordersSnapshot) return;
    ordersSnapshot = snapshot;
    $("order-count").textContent = orders.length;
    const list = $("orders");
    list.replaceChildren();
    if (!orders.length) {
      list.append(
        element(
          "div",
          "empty",
          "Пока нет заказов. Создайте первый — он появится здесь.",
        ),
      );
      return;
    }
    for (const order of [...orders].reverse()) {
      const row = element("article", "order-row", "");
      const details = element("div", "order-details", "");
      details.append(element("p", "order-description", order.description));
      const date = new Date(order.created_at).toLocaleString("ru-RU", {
        dateStyle: "short",
        timeStyle: "short",
      });
      details.append(element("p", "order-meta", `${date} · № ${order.id}`));
      const status = element("div", "order-status", "");
      const statuses = {
        NEW: ["pending", "Ожидает оплаты"],
        FINISHED: ["paid", "Оплачен"],
        CANCELLED: ["cancelled", "Отменён"],
      };
      const [style, label] = statuses[order.status] || [
        "pending",
        order.status,
      ];
      status.append(element("span", `status ${style}`, label));
      const reasons = {
        account_not_found: "Счёт не создан",
        insufficient_funds: "Недостаточно средств",
      };
      if (order.reason)
        status.append(
          element("p", "reason", reasons[order.reason] || order.reason),
        );
      row.append(
        details,
        element("p", "order-amount", formatMoney(order.amount)),
        status,
      );
      list.append(row);
    }
  }

  async function refresh() {
    if (refreshing || !user) return;
    const current = generation;
    refreshing = true;
    $("refresh").disabled = true;
    const [account, orders] = await Promise.allSettled([
      request("/accounts/balance"),
      request("/orders"),
    ]);
    if (current !== generation) return;
    const errors = [];
    if (account.status === "fulfilled") {
      hasAccount = true;
      $("balance").textContent = formatMoney(account.value.balance);
      $("account-state").textContent = "Доступно для покупок";
    } else {
      if (account.reason.status === 404) hasAccount = false;
      $("balance").textContent = "—";
      $("account-state").textContent =
        account.reason.status === 404
          ? "У этого пользователя ещё нет счёта."
          : "Не удалось загрузить счёт.";
      if (account.reason.status !== 404)
        errors.push(`Счёт: ${explain(account.reason)}`);
    }
    if (orders.status === "fulfilled") renderOrders(orders.value);
    else {
      errors.push(`Заказы: ${explain(orders.reason)}`);
      if (!ordersSnapshot)
        $("orders").replaceChildren(
          element(
            "div",
            "empty",
            "Заказы недоступны. Попробуйте обновить страницу позже.",
          ),
        );
    }
    $("sync-state").textContent = errors.join(" ");
    refreshing = false;
    $("refresh").disabled = false;
    controls();
  }

  async function mutate(kind, form, body) {
    if (mutating) return;
    const current = generation;
    const operation = loadOperation(kind) || { key: crypto.randomUUID(), body };
    // Keep the same payload and key after an uncertain result, including a reload.
    saveOperation(kind, operation);
    mutating = true;
    controls();
    notice("Отправляем запрос…");
    try {
      await request(kind === "topup" ? "/accounts/topups" : "/orders", {
        method: "POST",
        ...operation,
      });
      if (current !== generation) return;
      saveOperation(kind, null);
      form.reset();
      notice(
        kind === "topup"
          ? "Счёт пополнен."
          : "Заказ создан. Ожидаем результат оплаты — статус обновится автоматически.",
      );
    } catch (error) {
      if (current !== generation) return;
      // A server error may arrive after a commit. Retrying must keep its key.
      if (
        error.status >= 400 &&
        error.status < 500 &&
        error.status !== 408 &&
        error.status !== 429
      )
        saveOperation(kind, null);
      notice(
        `${explain(error)}${loadOperation(kind) ? " Результат неизвестен. Нажмите повтор запроса — повторного списания не будет." : ""}`,
        true,
      );
    } finally {
      if (current === generation) {
        mutating = false;
        controls();
        await refresh();
      }
    }
  }

  function connect() {
    let next;
    try {
      next = normalizeUser($("user-id").value);
    } catch (error) {
      notice(error.message, true);
      return;
    }
    controller?.abort();
    controller = new AbortController();
    generation++;
    user = next;
    storageSet("vyshmarket.user", user);
    $("user-id").value = user;
    refreshing = false;
    mutating = false;
    hasAccount = null;
    ordersSnapshot = "";
    $("order-count").textContent = "0";
    $("balance").textContent = "—";
    $("account-state").textContent = "Загружаем счёт…";
    $("sync-state").textContent = "";
    $("orders").replaceChildren(element("div", "empty", "Загружаем заказы…"));
    topupForm.reset();
    orderForm.reset();
    for (const [kind, amountID] of [
      ["topup", "topup-amount"],
      ["order", "order-amount"],
    ]) {
      const operation = loadOperation(kind);
      if (!operation) continue;
      $(amountID).value = formatMoney(operation.body.amount).replace(
        /\s*₽$/,
        "",
      );
      if (kind === "order")
        $("order-description").value = operation.body.description;
    }
    const unresolved = loadOperation("topup") || loadOperation("order");
    notice(
      unresolved
        ? "Есть запрос с неизвестным результатом. Повторите его соответствующей кнопкой — ключ операции сохранён."
        : "",
    );
    controls();
    refresh();
  }

  userForm.addEventListener("submit", (event) => {
    event.preventDefault();
    connect();
  });
  $("refresh").addEventListener("click", refresh);
  $("create-account").addEventListener("click", async () => {
    if (mutating) return;
    const current = generation;
    mutating = true;
    controls();
    try {
      await request("/accounts", { method: "POST" });
      if (current === generation) notice("Счёт готов. Можно пополнить баланс.");
    } catch (error) {
      if (current === generation) notice(explain(error), true);
    } finally {
      if (current === generation) {
        mutating = false;
        controls();
        await refresh();
      }
    }
  });
  topupForm.addEventListener("submit", (event) => {
    event.preventDefault();
    try {
      mutate(
        "topup",
        topupForm,
        loadOperation("topup")?.body || {
          amount: parseAmount($("topup-amount").value),
        },
      );
    } catch (error) {
      notice(error.message, true);
    }
  });
  orderForm.addEventListener("submit", (event) => {
    event.preventDefault();
    try {
      const description = $("order-description").value.trim();
      if (
        !loadOperation("order") &&
        (!description || new TextEncoder().encode(description).length > 2000)
      ) {
        throw new Error(
          "Введите описание заказа длиной до 2000 байт (до 1000 русских букв).",
        );
      }
      mutate(
        "order",
        orderForm,
        loadOperation("order")?.body || {
          amount: parseAmount($("order-amount").value),
          description,
        },
      );
    } catch (error) {
      notice(error.message, true);
    }
  });
  const savedUser = storageGet("vyshmarket.user");
  if (savedUser) $("user-id").value = savedUser;
  connect();
  setInterval(() => {
    if (!document.hidden && !mutating) refresh();
  }, 3000);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) refresh();
  });
}
