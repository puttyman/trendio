const serviceMode = document.querySelector("#service-mode");
const serviceOptions = document.querySelector("#service-options");

function updateServiceOptions() {
  const showServices = serviceMode.value !== "";
  serviceOptions.hidden = !showServices;
  serviceOptions.disabled = !showServices;
}

serviceMode.addEventListener("change", updateServiceOptions);
updateServiceOptions();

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
