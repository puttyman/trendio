const setup = document.querySelector("#setup");
const checked = (name) => [...setup.querySelectorAll(`input[name="${name}"]:checked`)];
const tiles = [...setup.querySelectorAll(".tile")];

function servedIn(tile, country) {
  const codes = tile.dataset.countries;
  if (tile.dataset.missing.split(" ").includes(country.dataset.code)) return false;
  return codes === "" || codes.split(" ").includes(country.dataset.code);
}

function matchesAvailability(tile) {
  return (Number(tile.dataset.offers) & Number(checked("access")[0].dataset.offers)) !== 0;
}

// Mirrors preferences.variants and chartRequest.name in addon.go.
function listCatalogs() {
  const separate = checked("service-mode")[0].value === "separate";
  const period = checked("period")[0].dataset.label;
  const groups = [];
  for (const type of checked("type")) {
    const names = [];
    for (const country of checked("country")) {
      let prefixes = [""];
      if (separate) {
        prefixes = tiles
          .filter((tile) => tile.control.checked && servedIn(tile, country) && matchesAvailability(tile))
          .map((tile) => tile.control.dataset.label + " · ");
      }
      for (const prefix of prefixes) {
        for (const ranking of checked("ranking")) {
          const trending = period === "Daily" ? "Trending" : period + " Trending";
          names.push(prefix + country.dataset.label + " · " + (ranking.value === "trending" ? trending : ranking.dataset.label));
        }
      }
    }
    groups.push({ label: type.dataset.label, names });
  }
  return groups;
}

function findProblem(total) {
  if (checked("country").length === 0) return ["Choose at least one country.", "#countries"];
  if (checked("service-mode")[0].value !== "" && checked("provider").length === 0) {
    return ["Choose at least one service.", "#service-options"];
  }
  if (checked("type").length === 0) return ["Choose movies, TV series or both.", "#types"];
  if (checked("ranking").length === 0) return ["Choose at least one ranking.", "#rankings"];
  if (total === 0) return ["Choose a service that matches your countries and availability.", "#service-options"];
  return null;
}

function updateServices() {
  const options = document.querySelector("#service-options");
  options.hidden = checked("service-mode")[0].value === "";
  options.disabled = options.hidden;

  const selectedCountries = checked("country");
  let hiddenCount = 0;
  for (const tile of tiles) {
    const inCountries = selectedCountries.length === 0 || selectedCountries.some((country) => servedIn(tile, country));
    const available = inCountries && matchesAvailability(tile);
    // A selected service stays visible so it can still be deselected.
    tile.hidden = !available && !tile.control.checked;
    tile.classList.toggle("unavailable", !available);
    tile.title = available ? "" : "Not available with your countries and availability";
    if (tile.hidden) hiddenCount++;
  }
  const note = document.querySelector("#hidden-services");
  note.hidden = hiddenCount === 0;
  note.textContent = (hiddenCount === 1 ? "1 more service doesn’t" : hiddenCount + " more services don’t") +
    " match your countries and availability.";
}

let problem = null;

function updatePreview() {
  const groups = listCatalogs();
  const total = groups.reduce((sum, group) => sum + group.names.length, 0);
  problem = findProblem(total);
  const label = total === 1 ? "catalog" : "catalogs";
  document.querySelector("[data-count]").textContent = problem ? 0 : total;
  document.querySelector("[data-count-label]").textContent = problem ? "catalogs" : label;
  document.querySelector("#preview-hint").textContent = problem
    ? problem[0]
    : "This is what you’ll see in Stremio’s Discover tab.";
  setup.classList.toggle("incomplete", problem !== null);
  document.querySelector("#bar-status").textContent = problem ? problem[0] : total + " " + label;

  const list = document.querySelector("#preview-list");
  list.hidden = problem !== null;
  list.replaceChildren(...(problem ? [] : groups).flatMap((group) => {
    const heading = document.createElement("h3");
    heading.textContent = group.label;
    const items = document.createElement("ul");
    items.append(...group.names.map((name) => {
      const item = document.createElement("li");
      item.textContent = name;
      return item;
    }));
    return [heading, items];
  }));
}

function update() {
  document.querySelector("#period").hidden = !checked("ranking").some((ranking) => ranking.value === "trending");
  updateServices();
  updatePreview();
}

document.querySelector("#preview").hidden = false;
setup.addEventListener("change", update);
setup.addEventListener("submit", (event) => {
  if (!problem) return;
  event.preventDefault();
  const section = document.querySelector(problem[1]);
  section.querySelector("label:not([hidden]) input")?.focus({ preventScroll: true });
  section.scrollIntoView({ block: "center" });
});
// Browsers can restore earlier choices when returning to this page.
window.addEventListener("pageshow", update);
update();

const manifestField = document.querySelector("#manifest-url");
if (manifestField) {
  const manifest = new URL(manifestField.value, window.location.origin);
  manifestField.value = manifest.href;

  if (manifest.protocol === "https:") {
    const openStremio = document.querySelector("#open-stremio");
    openStremio.href = "stremio://" + manifest.host + manifest.pathname;
    openStremio.hidden = false;
  }

  const copyButton = document.querySelector("#copy-url");
  const copyStatus = document.querySelector("#copy-status");
  copyButton.hidden = false;
  copyButton.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(manifest.href);
      copyStatus.textContent = "Link copied.";
    } catch {
      manifestField.focus();
      manifestField.select();
      copyStatus.textContent = "The link is selected and ready to copy.";
    }
  });
}
