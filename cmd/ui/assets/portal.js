(function () {
  "use strict";

  // The API resolves the portal tenant from deployment configuration. A tenant
  // from the URL would let a guest choose another login or catalogue scope,
  // so it is intentionally never read from browser context.
  var portalConfig = window.NETCORE_PORTAL_CONFIG || {};
  var liveMode = portalConfig.mode === "live";
  var accountsEnabled = liveMode && portalConfig.accountsEnabled === true;
  var paymentsEnabled = liveMode && portalConfig.paymentsEnabled === true;
  var voucherSalesEnabled = liveMode && portalConfig.voucherSalesEnabled === true;
  var voucherGuestEnabled = liveMode && portalConfig.voucherGuestEnabled === true;
  var checkoutStorage = window.NetCorePortalCheckout || null;
	var pricing = window.NetCorePortalPricing || null;
  var accountPresentation = window.NetCorePortalAccount || null;
  var recovery = window.NetCorePortalRecovery || null;
  var postLoginNavigation = window.NetCorePortalNavigation || null;
  var registration = window.NetCorePortalRegistration || null;
  var voucherGuest = window.NetCorePortalVouchers || null;
  var connection = readConnectionContext();
  var storedPaymentReturn = checkoutStorage ? checkoutStorage.readPaymentReturn(window.sessionStorage) : null;
  if (!connection && storedPaymentReturn) connection = storedPaymentReturn.connection;
  var returningPaymentReference = readReturnedPaymentReference() || (storedPaymentReturn && storedPaymentReturn.reference) || "";
  if (!returningPaymentReference && checkoutStorage) {
    try {
      var savedVoucherReference = window.sessionStorage.getItem("netcore.portal.voucher.payment.reference");
      if (checkoutStorage.validReference(savedVoucherReference)) returningPaymentReference = savedVoucherReference;
    } catch (_) { /* payment reference remains in the callback URL */ }
  }

  var views = {
    home: document.querySelector("#access-view"),
    plans: document.querySelector("#plans-view"),
    register: document.querySelector("#register-view"),
    verify: document.querySelector("#verify-view"),
    login: document.querySelector("#login-view"),
    resetRequest: document.querySelector("#reset-request-view"),
    resetConfirm: document.querySelector("#reset-confirm-view"),
    account: document.querySelector("#account-view")
  };
  var planStatus = document.querySelector("#plan-status");
  var planGrid = document.querySelector("#portal-plans");
  var checkoutDeviceField = document.querySelector("#checkout-device-field");
  var checkoutDevice = document.querySelector("#checkout-device");
  var checkoutSubmit = document.querySelector("#checkout-submit");
  var registerStatus = document.querySelector("#register-status");
  var verifyStatus = document.querySelector("#verify-status");
  var loginStatus = document.querySelector("#login-status");
  var resetRequestStatus = document.querySelector("#reset-request-status");
  var resetConfirmStatus = document.querySelector("#reset-confirm-status");
  var voucherStatus = document.querySelector("#voucher-status");
  var registerForm = document.querySelector("#portal-register");
  var verifyForm = document.querySelector("#portal-verify-email");
  var loginForm = document.querySelector("#portal-login");
  var resetRequestForm = document.querySelector("#portal-reset-request");
  var resetConfirmForm = document.querySelector("#portal-reset-confirm");
  var voucherForm = document.querySelector("#portal-voucher");
  var loginSubmit = loginForm.querySelector("button[type=submit]");
  var accountStatus = document.querySelector("#account-status");
  var accountSubscriptions = document.querySelector("#account-subscriptions");
  var accountPayments = document.querySelector("#account-payments");
  var voucherSection = document.querySelector("#account-vouchers-section");
  var voucherOrderForm = document.querySelector("#portal-voucher-order");
  var voucherQuoteStatus = document.querySelector("#voucher-quote");
  var voucherBatchList = document.querySelector("#account-voucher-batches");
  var voucherBatchMore = document.querySelector("#voucher-batches-more");
  var voucherAccountStatus = document.querySelector("#account-voucher-status");
  var voucherNextCursor = "";
  var voucherOrderKey = "";
  if (voucherSection) voucherSection.hidden = !voucherSalesEnabled;
  // Keep the bearer-code form out of the way until the customer explicitly
  // chooses it. This does not change redemption: codes still work for any
  // device and are normalized before they leave the browser.
  if (voucherForm) voucherForm.hidden = true;
  var buyVouchersButton = document.querySelector("#portal-buy-vouchers");
  if (buyVouchersButton) buyVouchersButton.hidden = !voucherSalesEnabled;
  var useVoucherButton = document.querySelector("#portal-use-voucher");
  if (useVoucherButton) useVoucherButton.hidden = !voucherGuestEnabled;
  var catalogueLoading = false;
  var catalogueLoaded = false;
  var selectedPlanName = "";
  var selectedPlanID = "";
  var selectedDeviceID = "";
  var pendingRegistration = null;
  var pendingPasswordReset = null;
  var customerAuthenticated = false;
  var checkoutPending = false;
  var accountRequested = false;
  var customerGreeting = document.querySelector("#portal-customer-greeting");

  function setCustomerGreeting(name) {
    if (!customerGreeting) return;
    var value = String(name || "").trim();
    customerGreeting.textContent = value ? "Hi, " + value : "Secure sign-in";
  }

  function showView(name) {
    Object.keys(views).forEach(function (key) {
      views[key].hidden = key !== name;
      views[key].classList.toggle("active", key === name);
    });
    if (name === "plans") loadCatalogue();
    if (name === "register") registerStatus.textContent = selectedPlanName ? "Continue with " + selectedPlanName + "." : "";
    if (name === "login") loginStatus.textContent = "";
  }

  function setPortalStatus(target, message, state) {
    if (!target) return;
    target.textContent = message || "";
    target.classList.toggle("is-error", state === "error");
    target.classList.toggle("is-success", state === "success");
  }

  document.addEventListener("click", function (event) {
    var action = event.target.closest("[data-action]");
    if (action) {
      if (action.dataset.action === "home") showView("home");
      if (action.dataset.action === "plans") showView("plans");
      if (action.dataset.action === "register") showView("register");
      if (action.dataset.action === "login") showView("login");
      if (action.dataset.action === "reset-request") showView("resetRequest");
      if (action.dataset.action === "account") {
        // The home-page action is also the normal sign-in route for a device
        // that arrived from RouterOS.  Preserve explicit account management
        // only outside a captive connection; otherwise a successful login
        // must continue directly to the one-time HotSpot handoff.
        accountRequested = !connection;
        if (customerAuthenticated) {
          showView("account");
          loadCustomerAccount();
        } else {
          showView("login");
        }
      }
      if (action.dataset.action === "renew") {
        accountRequested = false;
        showView("plans");
      }
      if (action.dataset.action === "buy-vouchers") {
        accountRequested = true;
        if (customerAuthenticated) {
          showView("account");
          loadCustomerAccount();
        } else {
          showView("login");
        }
      }
      if (action.dataset.action === "voucher") {
        if (!voucherForm || !voucherGuestEnabled) return;
        var willShowVoucherForm = voucherForm.hidden;
        voucherForm.hidden = !willShowVoucherForm;
        action.setAttribute("aria-expanded", String(willShowVoucherForm));
        if (willShowVoucherForm) {
          var voucherInput = voucherForm.querySelector("input[name=code]");
          if (voucherInput) voucherInput.focus();
        } else if (voucherStatus) {
          setPortalStatus(voucherStatus, "");
        }
      }
      if (action.dataset.action === "checkout") beginCheckout();
    }

    var plan = event.target.closest("[data-plan-id]");
    if (plan) {
      if (!liveMode) {
        planStatus.textContent = "Preview only — published plans appear here when the portal is live.";
        return;
      }
      if (!accountsEnabled) {
        planStatus.textContent = "Account setup is not available yet. Please contact support to purchase access.";
        return;
      }
      selectedPlanID = String(plan.dataset.planId || "");
      selectedPlanName = plan.dataset.planName || "your selected plan";
      if (customerAuthenticated) {
        loadCheckoutDevices();
        return;
      }
      showView("register");
    }
  });

  if (voucherForm) {
    voucherForm.addEventListener("submit", function (event) {
      event.preventDefault();
      if (!liveMode || !voucherGuestEnabled) {
        setPortalStatus(voucherStatus, "Guest voucher access is not enabled yet. Please contact support or sign in to a plan.", "error");
        return;
      }
      if (!connection) {
        setPortalStatus(voucherStatus, "Open this page from NetCore Wi‑Fi to use a voucher.", "error");
        return;
      }
      if (!voucherGuest) {
        setPortalStatus(voucherStatus, "Guest voucher entry is temporarily unavailable. Please try again shortly.", "error");
        return;
      }
      var fields = new FormData(voucherForm);
      var code = String(fields.get("code") || "");
      var validationMessage = voucherGuest.validateVoucherCode(code);
      if (validationMessage) {
        setPortalStatus(voucherStatus, validationMessage, "error");
        return;
      }
      var payload = voucherGuest.guestRequest(code, connection);
      if (!payload) {
        setPortalStatus(voucherStatus, "This voucher request could not be validated for this connection.", "error");
        return;
      }
      setFormSubmitting(voucherForm, true);
      setPortalStatus(voucherStatus, "Checking your voucher…");
      postJSON("/api/v1/portal/voucher-handoff", payload).then(function (result) {
        if (result.response.status === 202 && result.body && result.body.status === "QUEUED") {
          setPortalStatus(voucherStatus, "Voucher saved. It will start when the current plan ends.", "success");
          return;
        }
        if (!result.response.ok || !result.body || !result.body.redirect_url) {
          throw new Error(humanError(result.body, "This voucher could not be used right now. Please try again."));
        }
        window.location.replace(result.body.redirect_url);
      }).catch(function (error) {
        setPortalStatus(voucherStatus, error && error.message ? error.message : "This voucher could not be used right now. Please try again.", "error");
      }).finally(function () {
        setFormSubmitting(voucherForm, false);
      });
    });
  }

  registerForm.addEventListener("submit", function (event) {
    event.preventDefault();
    if (!liveMode) {
      setPortalStatus(registerStatus, "Preview only — account creation is available in the live portal.", "error");
      return;
    }
    if (!accountsEnabled) {
      setPortalStatus(registerStatus, "Account setup is not available yet. Please contact support for access.", "error");
      return;
    }
    var fields = new FormData(registerForm);
    var email = String(fields.get("email") || "");
    var phone = String(fields.get("phone") || "");
    var password = String(fields.get("password") || "");
    var registrationMessage = registration ? registration.validate(email, password, String(fields.get("confirm_password") || ""), phone) : "Account setup is temporarily unavailable. Please try again shortly.";
    if (registrationMessage) {
      setPortalStatus(registerStatus, registrationMessage, "error");
      return;
    }
    setFormSubmitting(registerForm, true);
      setPortalStatus(registerStatus, "Creating your account…");
      postJSON("/portal/auth/register", { email: email, phone: phone, password: password }).then(function (result) {
        if (!result.response.ok) {
          throw new Error(humanError(result.body, "We could not create your account. Please try again."));
        }
        if (!result.body.verification_required) {
          loginForm.elements.identifier.value = email;
          loginForm.elements.password.value = password;
          showView("login");
          loginStatus.textContent = "Account created. Sign in to continue.";
          return;
        }
        if (!result.body.challenge_id) throw new Error("We could not start email verification. Please try again.");
        pendingRegistration = {
        email: email,
        password: password,
        challengeID: String(result.body.challenge_id)
      };
      showView("verify");
      verifyStatus.textContent = "We sent a verification code to " + pendingRegistration.email + ".";
    }).catch(function (error) {
      setPortalStatus(registerStatus, error && error.message ? error.message : "We could not continue right now. Please try again shortly.", "error");
    }).finally(function () {
      setFormSubmitting(registerForm, false);
    });
  });

  verifyForm.addEventListener("submit", function (event) {
    event.preventDefault();
    if (!accountsEnabled) {
      verifyStatus.textContent = "Email verification is not available yet. Please contact support for access.";
      return;
    }
    if (!pendingRegistration) {
      showView("register");
      registerStatus.textContent = "Start account creation again to receive a new verification code.";
      return;
    }
    var fields = new FormData(verifyForm);
    setFormSubmitting(verifyForm, true);
    verifyStatus.textContent = "Verifying your email…";
    postJSON("/portal/auth/verify-email", {
      email: pendingRegistration.email,
      challenge_id: pendingRegistration.challengeID,
      code: fields.get("code")
    }).then(function (result) {
      if (!result.response.ok) {
        throw new Error(humanError(result.body, "The verification code is invalid or has expired."));
      }
      loginForm.elements.identifier.value = pendingRegistration.email;
      loginForm.elements.password.value = pendingRegistration.password;
      pendingRegistration = null;
      showView("login");
      loginStatus.textContent = "Email verified. Sign in to continue.";
    }).catch(function (error) {
      verifyStatus.textContent = error && error.message ? error.message : "We could not verify that code. Please try again.";
    }).finally(function () {
      setFormSubmitting(verifyForm, false);
    });
  });

  resetRequestForm.addEventListener("submit", function (event) {
    event.preventDefault();
    if (!liveMode || !accountsEnabled) {
      resetRequestStatus.textContent = "Password recovery is not available yet. Please contact support for access.";
      return;
    }
    if (!recovery) {
      resetRequestStatus.textContent = "Password recovery is temporarily unavailable. Please try again shortly.";
      return;
    }
    var fields = new FormData(resetRequestForm);
    var email = String(fields.get("email") || "");
    setFormSubmitting(resetRequestForm, true);
    resetRequestStatus.textContent = "Sending your recovery code…";
    postJSON("/portal/auth/password-reset/request", { email: email }).then(function (result) {
      if (!result.response.ok || !result.body.challenge_id) {
        throw new Error(humanError(result.body, "We could not send a recovery code. Please try again."));
      }
      pendingPasswordReset = recovery.createChallenge(email, String(result.body.challenge_id));
      if (!pendingPasswordReset) {
        throw new Error("We could not start password recovery. Please try again.");
      }
      showView("resetConfirm");
      resetConfirmStatus.textContent = "If this address can receive NetCore recovery messages, a code is on its way.";
    }).catch(function (error) {
      resetRequestStatus.textContent = error && error.message ? error.message : "We could not continue right now. Please try again shortly.";
    }).finally(function () {
      setFormSubmitting(resetRequestForm, false);
    });
  });

  resetConfirmForm.addEventListener("submit", function (event) {
    event.preventDefault();
    if (!recovery || !pendingPasswordReset) {
      showView("resetRequest");
      resetRequestStatus.textContent = "Start password recovery again to receive a new code.";
      return;
    }
    var fields = new FormData(resetConfirmForm);
    var password = String(fields.get("password") || "");
    if (!recovery.canConfirm(password, String(fields.get("confirm_password") || ""))) {
      resetConfirmStatus.textContent = "Passwords must match, be 4 to 12 characters, and use letters and numbers only.";
      return;
    }
    setFormSubmitting(resetConfirmForm, true);
    resetConfirmStatus.textContent = "Resetting your password…";
    postJSON("/portal/auth/password-reset/confirm", {
      email: pendingPasswordReset.email,
      challenge_id: pendingPasswordReset.challengeID,
      code: fields.get("code"),
      password: password
    }).then(function (result) {
      if (!result.response.ok) {
        throw new Error(humanError(result.body, "The recovery code is invalid or has expired."));
      }
      var email = pendingPasswordReset.email;
      pendingPasswordReset = null;
      resetConfirmForm.reset();
      loginForm.elements.identifier.value = email;
      showView("login");
      loginStatus.textContent = "Password reset. Sign in to continue.";
    }).catch(function (error) {
      resetConfirmStatus.textContent = error && error.message ? error.message : "We could not reset this password. Please try again.";
    }).finally(function () {
      setFormSubmitting(resetConfirmForm, false);
    });
  });

  loginForm.addEventListener("submit", function (event) {
    event.preventDefault();
    if (!liveMode) {
      loginStatus.textContent = "Preview only — a live sign-in will securely check your account and active plan.";
      return;
    }
    if (!accountsEnabled) {
      loginStatus.textContent = "Customer sign-in is not available yet. Please contact support for access.";
      return;
    }
    if (!connection && !returningPaymentReference && !accountRequested) {
      loginStatus.textContent = "Open this page from NetCore Wi-Fi to continue this connection.";
      return;
    }
    signInAndContinue();
  });

  function readConnectionContext() {
    var query = new URLSearchParams(window.location.search);
    var context = {
      client_mac: query.get("client_mac") || "",
      nas_address: query.get("nas_address") || "",
      hotspot_login_url: query.get("hotspot_login_url") || ""
    };
    if (!context.client_mac || !context.nas_address || !context.hotspot_login_url) {
      return null;
    }
    return context;
  }

  function endpoint(path) {
    return String(portalConfig.apiBase || "").replace(/\/$/, "") + path;
  }

  function readReturnedPaymentReference() {
    if (!checkoutStorage) return "";
    var query = new URLSearchParams(window.location.search);
    var reference = query.get("reference") || "";
    if (!checkoutStorage.validReference(reference)) return "";
    // The reference is not a credential, but it still has no value in the
    // address bar after we have captured it for a server-side verification.
    if (window.history && window.history.replaceState) {
      window.history.replaceState(null, "", window.location.pathname);
    }
    return reference;
  }

  function loadCatalogue() {
    if (!liveMode) {
      planGrid.replaceChildren();
      planStatus.textContent = "Preview only — published plans will appear here when the portal is live.";
      return;
    }
    if (catalogueLoading || catalogueLoaded) return;
    catalogueLoading = true;
    planStatus.textContent = "Loading available plans…";
    planGrid.replaceChildren();
    window.fetch(endpoint("/api/v1/portal/catalogue"), {
      credentials: "include",
      headers: { "Accept": "application/json" }
    }).then(function (response) {
      return responseBody(response).then(function (body) {
        if (!response.ok) throw new Error(humanError(body, "We could not load available plans."));
        return body;
      });
    }).then(function (body) {
      renderCatalogue(body && body.data);
      catalogueLoaded = true;
    }).catch(function (error) {
      planStatus.textContent = error && error.message ? error.message : "We could not load available plans.";
    }).finally(function () {
      catalogueLoading = false;
    });
  }

  function renderCatalogue(plans) {
    planGrid.replaceChildren();
    if (!Array.isArray(plans) || plans.length === 0) {
      planStatus.textContent = "No plans are available right now. Please contact support.";
      return;
    }
    plans.forEach(function (plan) {
      var option = document.createElement("button");
      option.className = "plan-option";
      option.type = "button";
      option.dataset.planId = String(plan.id || "");
      option.dataset.planName = String(plan.name || "Plan");

      var top = document.createElement("span");
      top.className = "plan-top";
      var name = document.createElement("b");
      name.textContent = String(plan.name || "Internet plan");
      var duration = document.createElement("em");
      duration.textContent = formatDuration(plan.duration_seconds);
      top.append(name, duration);

      var amounts = pricing && pricing.breakdown ? pricing.breakdown(plan) : null;
      if (!amounts) return;
      var price = document.createElement("strong");
      price.textContent = formatMoney(amounts.totalMinor, amounts.currency);
	  var breakdown = document.createElement("small");
	  breakdown.textContent = "Plan " + formatMoney(amounts.priceMinor, amounts.currency) + " · Bank charge " + formatMoney(amounts.bankChargeMinor, amounts.currency) + " · Total " + formatMoney(amounts.totalMinor, amounts.currency);
      var detail = document.createElement("small");
      detail.textContent = plan.description || accessHighlight(plan);
	  option.append(top, price, breakdown, detail);
      planGrid.append(option);
    });
    planStatus.textContent = "";
  }

  function loadCustomerAccount() {
    if (!liveMode || !accountsEnabled) {
      showView("login");
      loginStatus.textContent = "Customer account access is not available yet. Please contact support.";
      return Promise.resolve();
    }
    if (!customerAuthenticated) {
      accountRequested = true;
      showView("login");
      return Promise.resolve();
    }
    accountStatus.textContent = "Loading your account…";
    return window.fetch(endpoint("/api/v1/portal/account"), {
      credentials: "include",
      headers: { "Accept": "application/json" }
    }).then(function (response) {
      return responseBody(response).then(function (body) {
        return { response: response, body: body };
      });
    }).then(function (result) {
      if (result.response.status === 401) {
        customerAuthenticated = false;
        accountRequested = true;
        showView("login");
        loginStatus.textContent = "Sign in to view your plan and payments.";
        return;
      }
      if (!result.response.ok) {
        throw new Error(humanError(result.body, "We could not load your account. Please try again."));
      }
      renderCustomerAccount(accountPresentation ? accountPresentation.displayModel(result.body) : { subscriptions: [], payments: [], deviceReplacementEnabled: false });
      accountStatus.textContent = "";
      if (voucherSalesEnabled) loadVoucherBuyerArea();
    }).catch(function (error) {
      accountStatus.textContent = error && error.message ? error.message : "We could not load your account. Please try again shortly.";
    });
  }

  function renderCustomerAccount(account) {
    accountSubscriptions.replaceChildren();
    accountPayments.replaceChildren();
    if (!account || !Array.isArray(account.subscriptions) || account.subscriptions.length === 0) {
      appendAccountEmpty(accountSubscriptions, "No plans are linked to this account yet. Choose a plan to start access.");
    } else {
      account.subscriptions.forEach(function (subscription) {
        var row = accountRow(subscription.planName, subscription.status, subscription.status === "ACTIVE" && subscription.expiresAt ? "Expires " + formatPortalDate(subscription.expiresAt) : subscription.startsAt ? "Starts " + formatPortalDate(subscription.startsAt) : "Waiting for payment confirmation");
        var detail = document.createElement("small");
        var boundMAC = subscription.deviceMAC ? subscription.deviceMAC.toUpperCase().match(/.{2}/g).join(":") : "Not assigned";
        detail.textContent = "Device: " + (subscription.deviceLabel ? subscription.deviceLabel + " · " : "") + boundMAC + " · Payment: " + formatState(subscription.paymentStatus) + " · Remaining: " + (subscription.metered ? (subscription.remainingBytes == null ? "temporarily unavailable" : subscription.remainingBytes.toLocaleString() + " bytes") : "unmetered");
        row.append(detail);
        if (accountPresentation && accountPresentation.canMoveSubscription(subscription, connection, account.deviceReplacementEnabled, Date.now())) {
          var moveForm = document.createElement("form"), passwordLabel = document.createElement("label"), password = document.createElement("input"), move = document.createElement("button"), moveNote = document.createElement("small");
          passwordLabel.textContent = "Login password"; password.type = "password"; password.autocomplete = "current-password"; password.placeholder = "Enter your password"; password.required = true; passwordLabel.append(password);
          move.type = "submit"; move.className = "button"; move.textContent = "Move this plan to this Wi-Fi device";
          moveNote.textContent = "Disconnect the old device first. Your remaining time and quota stay the same.";
          moveForm.append(moveNote, passwordLabel, move);
          moveForm.addEventListener("submit", function (event) { event.preventDefault(); requestDeviceReplacement(subscription, move, password); });
          row.append(moveForm);
        }
        accountSubscriptions.append(row);
      });
    }
    if (!account || !Array.isArray(account.payments) || account.payments.length === 0) {
      appendAccountEmpty(accountPayments, "No payments have been recorded for this account yet.");
    } else {
      account.payments.forEach(function (payment) {
        var row = accountRow(formatMoney(payment.amountMinor, payment.currency), payment.status, "Paid on " + formatPortalDate(payment.createdAt));
        var detail = document.createElement("small");
        detail.textContent = "Reference: " + payment.reference;
        row.append(detail);
        accountPayments.append(row);
      });
    }
  }

  function loadVoucherBuyerArea() {
    window.fetch(endpoint("/api/v1/portal/catalogue"), { credentials: "include", headers: { "Accept": "application/json" } }).then(function (response) {
      return responseBody(response).then(function (body) { if (!response.ok) throw new Error(humanError(body, "Plans could not be loaded.")); return body; });
    }).then(function (body) {
      var select = voucherOrderForm.elements.plan_id;
      select.replaceChildren();
      (Array.isArray(body.data) ? body.data : []).forEach(function (plan) {
        var option = document.createElement("option"); option.value = String(plan.id || ""); option.textContent = String(plan.name || "Internet plan"); select.append(option);
      });
      if (select.options.length) updateVoucherQuote();
      else voucherQuoteStatus.textContent = "No plans are available for voucher purchase.";
    }).catch(function (error) { voucherQuoteStatus.textContent = error.message || "Plans could not be loaded."; });
    loadBuyerBatches(true);
  }

  function updateVoucherQuote() {
    var planID = String(voucherOrderForm.elements.plan_id.value || "");
    var quantity = Number(voucherOrderForm.elements.quantity.value);
    voucherOrderKey = "";
    if (!planID || !Number.isInteger(quantity) || quantity < 1 || quantity > 100) { voucherQuoteStatus.textContent = "Choose a plan and 1–100 vouchers."; return; }
    voucherQuoteStatus.textContent = "Calculating your price…";
    window.fetch(endpoint("/api/v1/voucher-orders/quote?plan_id=" + encodeURIComponent(planID) + "&quantity=" + quantity), { credentials: "include", headers: { "Accept": "application/json" } }).then(function (response) {
      return responseBody(response).then(function (body) { if (!response.ok) throw new Error(humanError(body, "A quote is unavailable.")); return body.data; });
    }).then(function (quote) {
      voucherQuoteStatus.textContent = "Each " + formatMoney(quote.unit_base_minor, quote.currency) + " · Discount " + formatMoney(quote.unit_discount_minor, quote.currency) + " each · Bank charge " + formatMoney(quote.bank_charge_minor, quote.currency) + " once · Total " + formatMoney(quote.total_minor, quote.currency);
    }).catch(function (error) { voucherQuoteStatus.textContent = error.message || "A quote is unavailable."; });
  }

  function loadBuyerBatches(reset) {
    var path = "/api/v1/vouchers/my-batches?limit=20" + (!reset && voucherNextCursor ? "&cursor=" + encodeURIComponent(voucherNextCursor) : "");
    if (reset) { voucherNextCursor = ""; voucherBatchList.replaceChildren(); }
    voucherAccountStatus.textContent = "Loading voucher batches…";
    window.fetch(endpoint(path), { credentials: "include", headers: { "Accept": "application/json" } }).then(function (response) {
      return responseBody(response).then(function (body) { if (!response.ok) throw new Error(humanError(body, "Voucher batches could not be loaded.")); return body; });
    }).then(function (body) {
      var batches = Array.isArray(body.data) ? body.data : [];
      batches.forEach(renderBuyerBatch);
      voucherNextCursor = body.meta && body.meta.next_cursor ? String(body.meta.next_cursor) : "";
      voucherBatchMore.hidden = !voucherNextCursor;
      voucherAccountStatus.textContent = "";
      if (reset && !batches.length) appendAccountEmpty(voucherBatchList, "No voucher batches yet.");
    }).catch(function (error) { voucherAccountStatus.textContent = error.message || "Voucher batches could not be loaded."; });
  }

  function renderBuyerBatch(batch) {
    var row = accountRow(String(batch.plan_name || "Internet plan"), batch.status, String(batch.issued || 0) + " issued · " + String(batch.available || 0) + " unused");
    var form = document.createElement("form");
    var button = document.createElement("button"); button.type = "submit"; button.className = "secondary-action"; button.textContent = "Reveal codes";
    var print = document.createElement("button"); print.type = "button"; print.className = "secondary-action"; print.textContent = "Print PDF";
    var result = document.createElement("div"); result.setAttribute("role", "status");
    form.append(button, print); row.append(form, result);
	print.addEventListener("click", function () {
	  print.disabled = true; result.textContent = "Preparing printable vouchers…";
	  window.fetch(endpoint("/api/v1/vouchers/batches/" + encodeURIComponent(batch.id) + "/print"), { method: "POST", credentials: "include", headers: { "Content-Type": "application/json", "Accept": "application/pdf" }, body: "{}" }).then(function (response) {
	    if (!response.ok) return responseBody(response).then(function (body) { throw new Error(humanError(body, "Printable vouchers could not be created.")); });
	    return response.blob();
	  }).then(function (blob) { var url = URL.createObjectURL(blob), link = document.createElement("a"); link.href = url; link.download = "voucher-batch-" + String(batch.id || "").slice(0, 8) + ".pdf"; document.body.append(link); link.click(); link.remove(); window.setTimeout(function () { URL.revokeObjectURL(url); }, 1000); result.textContent = "Printable PDF downloaded."; }).catch(function (error) { result.textContent = error.message || "Printable vouchers could not be created."; }).finally(function () { print.disabled = false; });
	});
    form.addEventListener("submit", function (event) {
      event.preventDefault(); button.disabled = true; result.textContent = "Checking access…";
      postJSON("/api/v1/vouchers/batches/" + encodeURIComponent(batch.id) + "/reveal", {}).then(function (response) {
        if (!response.response.ok || !Array.isArray(response.body.data)) throw new Error(humanError(response.body, "Codes could not be retrieved."));
        result.replaceChildren();
        response.body.data.forEach(function (item) { var code = document.createElement("code"); code.className = "voucher-code"; code.textContent = String(item.code || ""); result.append(code); });
      }).catch(function (error) { result.textContent = error.message || "Codes could not be retrieved."; }).finally(function () { button.disabled = false; });
    });
    voucherBatchList.append(row);
  }

  if (voucherSalesEnabled) {
    voucherOrderForm.addEventListener("change", updateVoucherQuote);
    voucherBatchMore.addEventListener("click", function () { loadBuyerBatches(false); });
    voucherOrderForm.addEventListener("submit", function (event) {
      event.preventDefault();
      var planID = String(voucherOrderForm.elements.plan_id.value || "");
      var quantity = Number(voucherOrderForm.elements.quantity.value);
      if (!planID || !Number.isInteger(quantity) || quantity < 1 || quantity > 100) { voucherQuoteStatus.textContent = "Choose a plan and 1–100 vouchers."; return; }
      if (!voucherOrderKey) voucherOrderKey = newBrowserKey();
      setFormSubmitting(voucherOrderForm, true); voucherQuoteStatus.textContent = "Preparing secure payment…";
      postJSON("/api/v1/voucher-orders", { plan_id: planID, quantity: quantity }, { "Idempotency-Key": voucherOrderKey }).then(function (result) {
        if (!result.response.ok || !result.body.reference || !result.body.authorization_url) throw new Error(humanError(result.body, "Voucher checkout could not start."));
        var checkoutURL = new URL(String(result.body.authorization_url));
        if (checkoutURL.protocol !== "https:") throw new Error("The payment service returned an unsafe checkout link.");
        if (checkoutStorage && checkoutStorage.validReference(result.body.reference)) {
          try { window.sessionStorage.setItem("netcore.portal.voucher.payment.reference", result.body.reference); } catch (_) { /* callback still carries the reference */ }
        }
        window.location.assign(checkoutURL.href);
      }).catch(function (error) { voucherQuoteStatus.textContent = error.message || "Voucher checkout could not start."; }).finally(function () { setFormSubmitting(voucherOrderForm, false); });
    });
  }

  function requestDeviceReplacement(subscription, button, password) {
    if (!connection || !password.value) return;
    button.disabled = true;
    accountStatus.textContent = "Checking your password and moving the plan…";
    var currentPassword = password.value; password.value = "";
    postJSON("/api/v1/portal/device-replacement/request", { subscription_id: subscription.id, client_mac: connection.client_mac, nas_address: connection.nas_address, password: currentPassword }).then(function (result) {
      if (!result.response.ok) throw new Error(humanError(result.body, "Could not move this plan."));
      accountStatus.textContent = "Asking the MikroTik to confirm this device…";
      return finishHandoff();
    }).catch(function (error) { accountStatus.textContent = error.message || "Device move failed."; }).finally(function () { button.disabled = false; });
  }

  function accountRow(title, status, detail) {
    var row = document.createElement("article");
    row.className = "account-row";
    var top = document.createElement("div");
    top.className = "account-row-top";
    var heading = document.createElement("b");
    heading.textContent = title;
    var badge = document.createElement("span");
    badge.className = "account-status " + String(status || "").toLowerCase();
    badge.textContent = formatState(status);
    top.append(heading, badge);
    var description = document.createElement("small");
    description.textContent = detail;
    row.append(top, description);
    return row;
  }

  function appendAccountEmpty(container, message) {
    var empty = document.createElement("p");
    empty.className = "account-empty";
    empty.textContent = message;
    container.append(empty);
  }

  function formatPortalDate(value) {
    var date = new Date(value);
    if (Number.isNaN(date.getTime())) return "an upcoming date";
    try {
      return new Intl.DateTimeFormat("en-NG", { dateStyle: "medium", timeStyle: "short" }).format(date);
    } catch (_) {
      return date.toLocaleString();
    }
  }

  function formatState(value) {
    return String(value || "Unknown").toLowerCase().replace(/_/g, " ").replace(/\b\w/g, function (character) { return character.toUpperCase(); });
  }

  function formatDuration(value) {
    var seconds = Number(value);
    if (!Number.isFinite(seconds) || seconds <= 0) return "Fixed-duration access";
    if (seconds % 86400 === 0) {
      var days = seconds / 86400;
      return days === 1 ? "1 day" : days + " days";
    }
    if (seconds % 3600 === 0) {
      var hours = seconds / 3600;
      return hours === 1 ? "1 hour" : hours + " hours";
    }
    return "Fixed-duration access";
  }

  function formatMoney(minor, currency) {
    var amount = Number(minor) / 100;
    try {
      return new Intl.NumberFormat("en-NG", { style: "currency", currency: String(currency || "NGN") }).format(amount);
    } catch (_) {
      return String(currency || "NGN") + " " + amount.toFixed(2);
    }
  }

  function accessHighlight(plan) {
    var down = Math.round(Number(plan.download_bps) / 1000000);
    var devices = Number(plan.max_devices);
    var parts = [];
    if (Number.isFinite(down) && down > 0) parts.push("Up to " + down + " Mbps");
    if (Number.isFinite(devices) && devices > 0) parts.push(devices === 1 ? "1 device" : devices + " devices");
    return parts.length ? parts.join(" · ") : "Internet access";
  }

  function responseBody(response) {
    return response.json().catch(function () {
      return {};
    });
  }

  function humanError(body, fallback) {
    return body && body.error && body.error.message ? body.error.message : fallback;
  }

  function setSubmitting(submitting) {
    loginSubmit.disabled = submitting;
    loginSubmit.setAttribute("aria-busy", submitting ? "true" : "false");
  }

  function setFormSubmitting(form, submitting) {
    var submit = form.querySelector("button[type=submit]");
    submit.disabled = submitting;
    submit.setAttribute("aria-busy", submitting ? "true" : "false");
  }

  function postJSON(path, payload, headers) {
    var requestHeaders = { "Content-Type": "application/json" };
    if (headers) {
      Object.keys(headers).forEach(function (name) { requestHeaders[name] = headers[name]; });
    }
    return window.fetch(endpoint(path), {
      method: "POST",
      credentials: "include",
      headers: requestHeaders,
      body: JSON.stringify(payload)
    }).then(function (response) {
      return responseBody(response).then(function (body) {
        return { response: response, body: body };
      });
    });
  }

  function signInAndContinue() {
    var fields = new FormData(loginForm);
    loginStatus.textContent = "Checking your account…";
    setSubmitting(true);

    postJSON("/portal/auth/login", {
      identifier: fields.get("identifier"),
      password: fields.get("password")
    }).then(function (login) {
      if (!login.response.ok) {
        throw new Error(humanError(login.body, "We could not sign you in. Please try again."));
      }
      customerAuthenticated = true;
      setCustomerGreeting(login.body && login.body.display_name);
      // Capture and bind the live hotspot device at login time, not only when
      // the customer later opens checkout. This is what makes an active plan
      // discoverable for auto-login and gives administrators a LOGIN_SEEN
      // telemetry event even when the customer only opens the account view.
      return captureCurrentDevice().catch(function () { return null; }).then(function () {
        var destination = postLoginNavigation ? postLoginNavigation.destinationAfterSignIn({
          hasConnection: !!connection,
          hasReturningPayment: !!returningPaymentReference,
          hasSelectedPlan: !!selectedPlanID,
          accountRequested: accountRequested
        }) : (returningPaymentReference ? "payment" : (selectedPlanID ? "checkout" : (accountRequested || !connection ? "account" : "handoff")));
        if (destination === "payment") {
          return confirmReturnedPayment();
        }
        if (destination === "checkout") {
          showView("plans");
          return loadCheckoutDevices();
        }
        if (destination === "account") {
          showView("account");
          return loadCustomerAccount();
        }
        return finishHandoff();
      });
    }).catch(function (error) {
      loginStatus.textContent = error && error.message ? error.message : "We could not continue right now. Please try again shortly.";
    }).finally(function () {
      setSubmitting(false);
    });
  }

  function beginCheckout() {
    if (!paymentsEnabled) {
      planStatus.textContent = "Secure payment is not available yet. Please contact support to purchase access.";
      return Promise.resolve();
    }
    if (!selectedPlanID) {
      planStatus.textContent = "Choose an internet plan before continuing to payment.";
      return Promise.resolve();
    }
    if (!connection) {
      planStatus.textContent = "Open this page from NetCore Wi-Fi to purchase access for this device.";
      return Promise.resolve();
    }
    var request = checkoutStorage && checkoutStorage.paymentRequest ? checkoutStorage.paymentRequest(selectedPlanID, selectedDeviceID) : null;
    if (!request) {
      planStatus.textContent = "Choose the device this plan is for before continuing to payment.";
      return Promise.resolve();
    }
    if (checkoutPending) return Promise.resolve();
    checkoutPending = true;
    planStatus.textContent = "Preparing secure payment for " + selectedPlanName + "…";
    var idempotencyKey = paymentIdempotencyKey(selectedPlanID, selectedDeviceID);
    return postJSON("/api/v1/payments", request, { "Idempotency-Key": idempotencyKey }).then(function (result) {
      if (!result.response.ok || !result.body.reference || !result.body.authorization_url) {
        throw new Error(humanError(result.body, "We could not start secure payment. Please try again."));
      }
      var checkoutURL = new URL(String(result.body.authorization_url));
      if (checkoutURL.protocol !== "https:") {
        throw new Error("The payment service returned an unsafe checkout link.");
      }
      if (checkoutStorage && checkoutStorage.validReference(String(result.body.reference))) {
        checkoutStorage.rememberPaymentReturn(window.sessionStorage, String(result.body.reference), connection);
      }
      clearPaymentAttempt();
      window.location.assign(checkoutURL.href);
    }).catch(function (error) {
      planStatus.textContent = error && error.message ? error.message : "We could not start secure payment. Please try again shortly.";
    }).finally(function () {
      checkoutPending = false;
    });
  }

  function confirmReturnedPayment() {
    if (!paymentsEnabled) {
      loginStatus.textContent = "Payment confirmation is not available yet. Please contact support with your Paystack receipt.";
      return Promise.resolve();
    }
    if (!returningPaymentReference) return Promise.resolve();
    loginStatus.textContent = "Confirming your payment securely…";
    return postJSON("/api/v1/payments/" + encodeURIComponent(returningPaymentReference) + "/verify", {}).then(function (result) {
      if (result.response.status === 401) {
        showView("login");
        loginStatus.textContent = "Sign in to securely confirm your payment.";
        return;
      }
      if (!result.response.ok) {
        throw new Error(humanError(result.body, "We could not confirm this payment yet. Please try again shortly."));
      }
      returningPaymentReference = "";
      if (checkoutStorage) checkoutStorage.clearPaymentReturn(window.sessionStorage);
      try { window.sessionStorage.removeItem("netcore.portal.voucher.payment.reference"); } catch (_) { /* storage may be unavailable */ }
      clearPaymentAttempt();
      if (result.body.voucher_order_id) {
        voucherOrderKey = "";
        showView("account");
        return loadCustomerAccount().then(function () { voucherAccountStatus.textContent = "Payment confirmed. Your voucher codes are ready to reveal below."; });
      }
      if (!connection) {
        showView("login");
        loginStatus.textContent = "Payment confirmed. Return to NetCore Wi-Fi to connect this device.";
        return;
      }
      return finishHandoff();
    }).catch(function (error) {
      loginStatus.textContent = error && error.message ? error.message : "We could not confirm this payment yet. Please try again shortly.";
    });
  }

  function finishHandoff() {
    if (!connection) return Promise.resolve();
    return postJSON("/api/v1/portal/handoff", connection).then(function (handoff) {
      if (handoff.response.status === 409 && handoff.body && handoff.body.error && handoff.body.error.code === "NO_ACTIVE_PLAN") {
        showView("plans");
        planStatus.textContent = handoff.body.error.message;
        return;
      }
      if (handoff.response.status === 409 && handoff.body && handoff.body.error && handoff.body.error.code === "PLAN_DEVICE_MISMATCH") {
        showView("account");
        accountStatus.textContent = handoff.body.error.message;
        return loadCustomerAccount();
      }
      if (!handoff.response.ok || !handoff.body.redirect_url) {
        throw new Error(humanError(handoff.body, "We could not finish this connection. Please try again."));
      }
      // The API validates this RouterOS URL against the registered NAS and
      // issues a 120-second, single-use token. Do not log or persist it.
      window.location.replace(handoff.body.redirect_url);
    });
  }

  function paymentIdempotencyKey(planID, deviceID) {
    var storageKey = "netcore.portal.payment.attempt.v1";
    try {
      var existing = JSON.parse(window.sessionStorage.getItem(storageKey) || "null");
      if (existing && existing.plan_id === planID && existing.device_id === deviceID && typeof existing.key === "string" && existing.key.length >= 16 && existing.key.length <= 200) {
        return existing.key;
      }
      var key = newBrowserKey();
      window.sessionStorage.setItem(storageKey, JSON.stringify({ plan_id: planID, device_id: deviceID, key: key }));
      return key;
    } catch (_) {
      return newBrowserKey();
    }
  }

  function clearPaymentAttempt() {
    try {
      window.sessionStorage.removeItem("netcore.portal.payment.attempt.v1");
    } catch (_) {
      // The server still protects the payment boundary if browser storage fails.
    }
  }

  checkoutDevice.addEventListener("change", function () {
    selectedDeviceID = String(checkoutDevice.value || "");
    checkoutSubmit.disabled = !selectedDeviceID;
  });

  function normalizeMAC(value) {
    var normalized = String(value || "").replace(/[^0-9a-f]/gi, "").toLowerCase();
    return normalized.length === 12 ? normalized : "";
  }

  function browserDeviceProfile() {
    var ua = String(navigator.userAgent || ""), model = "", type = /Mobile|Android|iPhone|iPad/i.test(ua) ? (/iPad|Tablet/i.test(ua) ? "tablet" : "phone") : "desktop";
    var android = ua.match(/Android[^;)]*;\s*(?:[a-z]{2}-[A-Z]{2};\s*)?([^;)]+?)(?:\s+Build\/[^;)]+)?[;)]/i);
    if (navigator.userAgentData && navigator.userAgentData.model) model = String(navigator.userAgentData.model);
    else if (/iPhone/i.test(ua)) model = "iPhone";
    else if (/iPad/i.test(ua)) model = "iPad";
    else if (android && android[1]) model = android[1].trim();
    if (!model) model = type === "desktop" ? "Desktop browser" : (type === "tablet" ? "Android tablet" : "Android phone");
    return { device_type: type, label: model.slice(0, 120) };
  }

  function captureCurrentDevice() {
    var currentMAC = connection ? normalizeMAC(connection.client_mac) : "";
    if (!customerAuthenticated || !currentMAC) return Promise.resolve(null);
    return window.fetch(endpoint("/api/v1/portal/devices"), {
      credentials: "include",
      headers: { "Accept": "application/json" }
    }).then(function (response) {
      return responseBody(response).then(function (body) {
        if (!response.ok) throw new Error(humanError(body, "We could not load your devices."));
        return Array.isArray(body.data) ? body.data : [];
      });
    }).then(function (devices) {
      var current = devices.find(function (device) { return String(device.normalized_mac || "") === currentMAC; });
      var profile = browserDeviceProfile();
      if (current) {
        return postJSON("/api/v1/portal/devices", { mac: connection.client_mac, label: current.label || profile.label, device_type: current.device_type || profile.device_type }).then(function (result) {
          return result.response.ok && result.body.data ? result.body.data : current;
        });
      }
      return postJSON("/api/v1/portal/devices", { mac: connection.client_mac, label: profile.label, device_type: profile.device_type }).then(function (result) {
        if (!result.response.ok || !result.body.data) throw new Error(humanError(result.body, "We could not register this Wi-Fi device."));
        return result.body.data;
      });
    }).then(function (device) {
      return postJSON("/api/v1/portal/devices/" + encodeURIComponent(device.id) + "/bind", {}).then(function (result) {
        if (!result.response.ok) throw new Error(humanError(result.body, "We could not bind this device session."));
        return device;
      });
    });
  }

  function loadCheckoutDevices() {
    if (!customerAuthenticated || !selectedPlanID) return Promise.resolve();
    checkoutDeviceField.hidden = false;
    checkoutSubmit.hidden = false;
    checkoutSubmit.disabled = true;
    planStatus.textContent = "Loading your devices…";
    return window.fetch(endpoint("/api/v1/portal/devices"), {
      credentials: "include",
      headers: { "Accept": "application/json" }
    }).then(function (response) {
      return responseBody(response).then(function (body) { return { response: response, body: body }; });
    }).then(function (result) {
      if (result.response.status === 401) {
        customerAuthenticated = false;
        setCustomerGreeting("");
        showView("login");
        loginStatus.textContent = "Sign in to choose the device for this plan.";
        return [];
      }
      if (!result.response.ok) throw new Error(humanError(result.body, "We could not load your devices."));
      return Array.isArray(result.body.data) ? result.body.data : [];
    }).then(function (devices) {
      devices = checkoutStorage && checkoutStorage.activeDevices ? checkoutStorage.activeDevices(devices) : [];
      var currentMAC = connection ? normalizeMAC(connection.client_mac) : "";
      var current = devices.find(function (device) { return String(device.normalized_mac || "") === currentMAC; });
      if (current) {
        return postJSON("/api/v1/portal/devices/" + encodeURIComponent(current.id) + "/bind", {}).then(function (result) {
          if (!result.response.ok) throw new Error(humanError(result.body, "We could not bind this device session."));
          return devices;
        });
      }
      if (!currentMAC) return devices;
      var profile = browserDeviceProfile();
      return postJSON("/api/v1/portal/devices", { mac: connection.client_mac, label: profile.label, device_type: profile.device_type }).then(function (result) {
        if (!result.response.ok || !result.body.data) throw new Error(humanError(result.body, "We could not register this Wi-Fi device."));
        devices.push(result.body.data);
        return postJSON("/api/v1/portal/devices/" + encodeURIComponent(result.body.data.id) + "/bind", {}).then(function (binding) {
          if (!binding.response.ok) throw new Error(humanError(binding.body, "We could not bind this device session."));
          return devices;
        });
      });
    }).then(function (devices) {
      if (!devices.length) throw new Error("Register a device before continuing to payment.");
      renderCheckoutDevices(devices);
      planStatus.textContent = "Choose the device this plan is for, then continue to payment.";
    }).catch(function (error) {
      planStatus.textContent = error && error.message ? error.message : "We could not load your devices.";
    });
  }

  function renderCheckoutDevices(devices) {
    checkoutDevice.replaceChildren();
    var currentMAC = connection ? normalizeMAC(connection.client_mac) : "";
    devices.forEach(function (device) {
      var id = String(device.id || "");
      if (!id) return;
      var option = document.createElement("option");
      option.value = id;
      option.textContent = String(device.label || device.normalized_mac || "Registered device");
      if (!selectedDeviceID && String(device.normalized_mac || "") === currentMAC) selectedDeviceID = id;
      checkoutDevice.append(option);
    });
    if (!selectedDeviceID && checkoutDevice.options.length) selectedDeviceID = checkoutDevice.options[0].value;
    checkoutDevice.value = selectedDeviceID;
    checkoutSubmit.disabled = !selectedDeviceID;
  }

  function newBrowserKey() {
    if (window.crypto && typeof window.crypto.randomUUID === "function") return window.crypto.randomUUID();
    var bytes = new Uint8Array(16);
    if (window.crypto && typeof window.crypto.getRandomValues === "function") {
      window.crypto.getRandomValues(bytes);
      return "portal-" + Array.prototype.map.call(bytes, function (value) { return value.toString(16).padStart(2, "0"); }).join("");
    }
    return "portal-" + String(Date.now()) + "-" + String(Math.random()).slice(2);
  }

  if (returningPaymentReference && paymentsEnabled) {
    showView("login");
    confirmReturnedPayment();
  }
}());
