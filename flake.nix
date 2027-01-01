{
  description = "marginalia: serve markdown docs with Pele-rendered mermaid and line-anchored comments, over tailscale serve";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      peleFor = pkgs: pkgs.fetchurl {
        url = "https://registry.npmjs.org/pele/-/pele-1.12.0.tgz";
        hash = "sha512-3OdOK6rvkaTB569R4/I8U0H82MqPRxj7vfkbowa2rRhgSBPFhvWlfFy5eae0jP+2A6hE8abE17nsdyxJz2VBiQ==";
      };
      vendorPele = pkgs: ''
        mkdir -p web/lib
        tar -xzf ${peleFor pkgs} -O package/dist/pele.js > web/lib/pele.js
      '';
    in
    {
      packages = forAll (pkgs: rec {
        marginalia = pkgs.buildGoModule {
          pname = "marginalia";
          version = "0.1.0";
          src = pkgs.lib.cleanSource ./.;
          vendorHash = "sha256-fF3nh7ioi0tZruITSwaVDLm9BzZpyM1ulO+KznfXTT4=";
          preBuild = vendorPele pkgs;
          ldflags = [ "-s" "-w" ];
          nativeBuildInputs = [ pkgs.makeWrapper ];
          # Prefer the system tailscale CLI (matches the running daemon); fall back to nixpkgs'.
          postInstall = ''
            wrapProgram $out/bin/marginalia --suffix PATH : ${pkgs.lib.makeBinPath [ pkgs.tailscale ]}
          '';
          meta = { mainProgram = "marginalia"; license = pkgs.lib.licenses.mit; };
        };
        default = marginalia;
      });

      # nixbot builds checks.<system>; the package is the check.
      checks = forAll (pkgs: { inherit (self.packages.${pkgs.system}) marginalia; });

      apps = forAll (pkgs: {
        default = { type = "app"; program = "${self.packages.${pkgs.system}.default}/bin/marginalia"; };
      });

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = [ pkgs.go pkgs.gopls ];
          shellHook = ''
            [ -f web/lib/pele.js ] || { ${vendorPele pkgs} }
          '';
        };
      });
    };
}
