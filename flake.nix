{
  description = "A focused two-line Zsh prompt with serialized asynchronous Git status";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      packages = forAllSystems (system:
        let pkgs = nixpkgs.legacyPackages.${system}; in {
          default = pkgs.buildGoModule {
            pname = "jafoprompt";
            version = "0.1.0";
            src = ./.;
            vendorHash = null;

            postInstall = ''
              install -Dm444 shell/jafoprompt.zsh \
                $out/share/zsh/jafoprompt/jafoprompt.zsh
              substituteInPlace $out/share/zsh/jafoprompt/jafoprompt.zsh \
                --replace-fail '@jafoprompt@' "$out/bin/jafoprompt"
            '';

            meta = {
              description = "Focused two-line Zsh prompt with asynchronous Git status";
              license = pkgs.lib.licenses.mit;
              mainProgram = "jafoprompt";
              platforms = systems;
            };
          };
          jafoprompt = self.packages.${system}.default;
        });

      checks = forAllSystems (system: {
        default = self.packages.${system}.default;
      });

      apps = forAllSystems (system: {
        default = {
          type = "app";
          program = "${self.packages.${system}.default}/bin/jafoprompt";
          meta.description = "Run jafoprompt";
        };
      });

      overlays.default = final: _prev: {
        jafoprompt = self.packages.${final.system}.default;
      };

      homeManagerModules.default = { pkgs, lib, ... }: {
        imports = [ ./nix/home-manager-module.nix ];
        programs.jafoprompt.package = lib.mkDefault self.packages.${pkgs.system}.default;
      };

      nixosModules.default = { pkgs, lib, ... }: {
        imports = [ ./nix/nixos-module.nix ];
        programs.jafoprompt.package = lib.mkDefault self.packages.${pkgs.system}.default;
      };
    };
}
