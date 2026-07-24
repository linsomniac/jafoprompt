{ config, lib, ... }:
let
  cfg = config.programs.jafoprompt;
in
{
  options.programs.jafoprompt = {
    enable = lib.mkEnableOption "jafoprompt";
    package = lib.mkOption {
      type = lib.types.package;
      description = "The jafoprompt package to install system-wide.";
    };
  };

  config = lib.mkIf cfg.enable {
    environment.systemPackages = [ cfg.package ];
  };
}
