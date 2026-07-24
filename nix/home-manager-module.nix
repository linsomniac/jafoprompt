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

    enableDaemon = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Run the shared Git worker as a systemd user service.";
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    programs.zsh.initContent = lib.mkAfter ''
      source ${cfg.package}/share/zsh/jafoprompt/jafoprompt.zsh
    '';

    systemd.user.services.jafoprompt = lib.mkIf cfg.enableDaemon {
      Unit = {
        Description = "jafoprompt shared Git status worker";
        Documentation = "https://github.com/linsomniac/jafoprompt";
      };
      Service = {
        ExecStart = "${cfg.package}/bin/jafoprompt daemon";
        Restart = "on-failure";
        RestartSec = 1;
      };
      Install.WantedBy = [ "default.target" ];
    };
  };
}
