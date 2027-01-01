{
  description = "NiriCast — Low-latency Niri (Wayland) screen casting to Smart TV browsers over WebRTC";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs:
        let
          pythonEnv = pkgs.python3.withPackages (ps: [ ps.pygobject3 ]);
          gstPlugins = with pkgs.gst_all_1; [
            gstreamer
            gst-plugins-base
            gst-plugins-good
            gst-plugins-bad
            gst-plugins-ugly
            pkgs.libnice
            pkgs.pipewire
          ];
          version = self.shortRev or "dev";
        in
        {
          default = self.packages.${pkgs.stdenv.hostPlatform.system}.niricast;
          niricast = pkgs.buildGoModule {
            pname = "niricast";
            inherit version;
            src = ./.;
            vendorHash = null;
            subPackages = [ "cmd/niricast" ];
            ldflags = [
              "-s"
              "-w"
              "-X main.version=${version}"
            ];

            nativeBuildInputs = [ pkgs.makeWrapper ];

            postInstall = ''
              install -Dm644 packaging/niricast.desktop $out/share/applications/niricast.desktop
              install -Dm644 internal/web/niricast.svg $out/share/icons/hicolor/scalable/apps/niricast.svg
              install -Dm644 LICENSE $out/share/licenses/niricast/LICENSE

              wrapProgram $out/bin/niricast \
                --prefix PATH : ${pkgs.lib.makeBinPath [
                  pythonEnv
                  pkgs.gst_all_1.gstreamer
                  pkgs.pipewire
                  pkgs.wireplumber
                  pkgs.xdg-utils
                ]} \
                --prefix GI_TYPELIB_PATH : "${pkgs.lib.makeSearchPathOutput "out" "lib/girepository-1.0" ([
                  pkgs.gobject-introspection
                ] ++ gstPlugins)}" \
                --prefix GST_PLUGIN_SYSTEM_PATH_1_0 : "${pkgs.lib.makeSearchPathOutput "out" "lib/gstreamer-1.0" gstPlugins}"
            '';

            meta = with pkgs.lib; {
              description = "Low-latency Niri (Wayland) screen casting to Smart TV browsers over WebRTC";
              homepage = "https://github.com/U23205221-S/NiriCast";
              license = licenses.mit;
              platforms = platforms.linux;
              mainProgram = "niricast";
            };
          };
        });

      apps = forAllSystems (pkgs: {
        default = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.niricast}/bin/niricast";
        };
      });
    };
}
