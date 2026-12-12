{
  description = "stumble development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      inherit (nixpkgs) lib;
      # No x86_64-darwin: nixos-unstable has dropped it.
      forAllSystems =
        f:
        lib.genAttrs [
          "x86_64-linux"
          "aarch64-linux"
          "aarch64-darwin"
        ] (system: f nixpkgs.legacyPackages.${system});
    in
    {
      devShells = forAllSystems (pkgs: {
        # Not mkShellNoCC: nixpkgs' Go enables cgo, and -race needs it.
        default = pkgs.mkShell {
          packages = [
            pkgs.go_1_27
            pkgs.gopls
            pkgs.golangci-lint
          ];
          # Never download another toolchain; go.mod's version must match this Go.
          env.GOTOOLCHAIN = "local";
        };
      });
    };
}
