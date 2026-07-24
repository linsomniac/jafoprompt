{ config, lib, pkgs, ... }:
let
  cfg = config.programs.jafoprompt;
in
{
  options.programs.jafoprompt = {
    enable = lib.mkEnableOption "the jafoprompt two-line asynchronous Zsh prompt";

    package = lib.mkOption {
      type = lib.types.package;
      description = "The jafoprompt package to use.";
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    programs.zsh.initContent = lib.mkAfter ''
      source ${cfg.package}/share/zsh/jafoprompt/jafoprompt.zsh
    '';
  };
}
