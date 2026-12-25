{ pkgs ? (
    let
      inherit (builtins) fetchTree fromJSON readFile;
      inherit ((fromJSON (readFile ./flake.lock)).nodes) nixpkgs gomod2nix;
    in
    import (fetchTree nixpkgs.locked) {
      overlays = [
        (import "${fetchTree gomod2nix.locked}/overlay.nix")
      ];
    }
  )
, buildGoApplication ? pkgs.buildGoApplication
}:

buildGoApplication {
  pname = "lanpilot";
  version = "2.1.0";
  pwd = ./.;
  src = ./.;
  modules = ./gomod2nix.toml;
  subPackages = [ "cmd/lanpilot" ];
  CGO_ENABLED = 0;

  meta = with pkgs.lib; {
    description = "Lightweight LAN control plane and observability daemon for Linux routers";
    homepage = "https://github.com/blesswinsamuel/lanpilot";
    mainProgram = "lanpilot";
  };
}
