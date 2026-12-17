(function () {
  "use strict";
  var apiBase = String(window.NETCORE_API_URL || window.location.origin).replace(/\/$/, "");
  var page = window.NetCoreLivePage;
  var requestVersion = 0;

  function text(value) { return value == null || value === "" ? "—" : String(value); }
  function request(query) {
    var version = ++requestVersion;
    var url = apiBase + "/api/v1/devices" + (query ? "?q=" + encodeURIComponent(query) : "");
    return fetch(url, { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } }).then(function (response) {
      return response.json().catch(function () { return {}; }).then(function (body) {
        if (!response.ok) throw new Error(body && body.error && body.error.message || "Devices could not be loaded.");
        return version === requestVersion ? body.data || [] : [];
      });
    });
  }
  function mac(value) { var raw = String(value || "").replace(/[^0-9a-f]/gi, "").toUpperCase(); return raw.length === 12 ? raw.match(/.{2}/g).join(":") : text(value); }
  function cell(row, value) { var td = document.createElement("td"); td.textContent = text(value); row.appendChild(td); }
  function render(devices) {
    if (page.current() !== "devices") return;
    var table = document.querySelector("#page-content .data-table"); if (!table) return;
    var body = table.querySelector("tbody"); body.replaceChildren();
    devices.forEach(function (device) {
      var row = document.createElement("tr"), name = document.createElement("td");
      name.textContent = (device.label || device.device_type || "Device") + " · " + mac(device.normalized_mac); row.appendChild(name);
      cell(row, device.customer_name || device.customer_number);
      cell(row, device.last_ip);
      cell(row, device.last_seen_at ? new Date(device.last_seen_at).toLocaleString("en-NG") : "Never");
      var status = document.createElement("td"), tag = document.createElement("span"); tag.className = "tag " + (device.status === "ACTIVE" ? "green" : "amber"); tag.textContent = text(device.status); status.appendChild(tag); row.appendChild(status);
      var action = document.createElement("td");
      var telemetry = document.createElement("button"); telemetry.type = "button"; telemetry.className = "button customer-row-action"; telemetry.textContent = "Telemetry";
      telemetry.onclick = function () { telemetry.disabled = true; fetch(apiBase + "/api/v1/devices/" + encodeURIComponent(device.id) + "/telemetry", { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } }).then(function (response) { if (!response.ok) throw new Error("Telemetry could not be loaded."); return response.json(); }).then(function (body) { var events = body && body.data || []; window.alert(events.length ? events.slice(0, 20).map(function (event) { var meta = event.device_metadata && typeof event.device_metadata === "object" ? " · " + (event.device_metadata.device_name || event.device_metadata.device_type || "") : ""; return new Date(event.occurred_at).toLocaleString("en-NG") + " · " + event.event_type + " · " + event.source + meta; }).join("\n") : "No telemetry events recorded."); }).catch(function (error) { window.alert(error.message); }).finally(function () { telemetry.disabled = false; }); };
      action.appendChild(telemetry);
      if (device.status === "ACTIVE") {
        var button = document.createElement("button"); button.type = "button"; button.className = "button customer-row-action"; button.textContent = "De-authenticate";
        button.onclick = function () { var confirmation = window.prompt("This blocks RADIUS access and closes active sessions. Type DEAUTHENTICATE to continue:"); if (confirmation !== "DEAUTHENTICATE") return; var reason = window.prompt("Reason for de-authenticating this device:"); if (!reason || !reason.trim()) return; button.disabled = true; fetch(apiBase + "/api/v1/devices/" + encodeURIComponent(device.id) + "/deauth", { method: "POST", credentials: "same-origin", cache: "no-store", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify({ reason: reason.trim() }) }).then(function (response) { if (!response.ok) throw new Error("The device could not be de-authenticated."); return response.json(); }).then(function (result) { window.alert("Device de-authenticated. Sessions closed: " + text(result && result.data && result.data.sessions_closed)); return request(""); }).then(render).catch(function (error) { window.alert(error.message); }).finally(function () { button.disabled = false; }); };
        action.appendChild(button);
      } else if (device.status === "BLOCKED") {
        var restore = document.createElement("button"); restore.type = "button"; restore.className = "button customer-row-action"; restore.textContent = "Reactivate";
        restore.onclick = function () { var reason = window.prompt("Reason for reactivating this device:"); if (!reason || !reason.trim()) return; restore.disabled = true; fetch(apiBase + "/api/v1/devices/" + encodeURIComponent(device.id) + "/reactivate", { method: "POST", credentials: "same-origin", cache: "no-store", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify({ reason: reason.trim() }) }).then(function (response) { if (!response.ok) throw new Error("The device could not be reactivated."); return request(""); }).then(render).catch(function (error) { window.alert(error.message); }).finally(function () { restore.disabled = false; }); };
        action.appendChild(restore);
      } else action.textContent = "No active access";
      row.appendChild(action); body.appendChild(row);
    });
    page.showState("devices", devices.length ? "records" : "empty", { message: "No registered devices match this view." });
  }
  function load() { if (page.current() !== "devices") return; request("").then(render).catch(function (error) { page.showState("devices", "error", { message: error.message }); }); }
  window.addEventListener("netcore:page-rendered", function (event) { if (event.detail === "devices") load(); });
}());
