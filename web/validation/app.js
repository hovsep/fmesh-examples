// Loads main.wasm, then calls the validateEmail function it exports.
const $ = (id) => document.getElementById(id);

async function load() {
  const go = new Go();
  const { instance } = await WebAssembly.instantiateStreaming(fetch("main.wasm"), go.importObject);
  go.run(instance); // main() exports validateEmail and keeps running
  $("input").disabled = false;
  $("validate").disabled = false;
  $("validate").textContent = "Validate";
  $("input").focus();
}

function render(report) {
  $("status").textContent = report.status;
  $("status").className = report.status.replaceAll(" ", "-");
  $("results").replaceChildren(...report.results.map((r) => {
    const tr = document.createElement("tr");
    tr.className = r.severity;
    for (const text of [r.severity, r.check, r.message]) {
      const td = document.createElement("td");
      td.textContent = text;
      tr.append(td);
    }
    return tr;
  }));
  $("trace").replaceChildren(...report.trace.map((names) => {
    const li = document.createElement("li");
    li.textContent = names.join(", ");
    return li;
  }));
  $("result").hidden = false;
  $("trace-panel").hidden = false;
}

$("form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    render(await validateEmail($("input").value));
  } catch (err) {
    $("status").textContent = "error: " + err.message;
    $("status").className = "invalid";
    $("results").replaceChildren();
    $("result").hidden = false;
    $("trace-panel").hidden = true;
  }
});

load().catch((err) => {
  $("validate").textContent = "Failed to load";
  console.error(err);
});
