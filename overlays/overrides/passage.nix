{ prev }:

# Sever legacy pass/gnupg passthru and drop clipboard/QR helpers so `passage -c`
# cannot leak plaintext secrets into desktop clipboard history managers.
prev.passage.override {
  pass = null;
  qrencode = null;
  wl-clipboard = null;
  xclip = null;
}
