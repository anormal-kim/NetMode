using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Shapes;
using System.Windows.Threading;
using NetMode.Services;
using Localization = NetMode.Services.Localization;
using Path = System.IO.Path;
using Shape = System.Windows.Shapes.Shape;

namespace NetMode;

/// <summary>
/// The NetSend tab (v0.6.0): nearby LAN devices, direct IP (WireGuard VPN or
/// other subnets), file and text/link sending, and the 6-digit SAS PIN
/// Accept/Reject dialog. All protocol and crypto work happens in the Go core
/// daemon; this view only polls the JSON status snapshot and forwards actions.
/// </summary>
public partial class NetSendView : UserControl
{
    private readonly DispatcherTimer _timer = new() { Interval = TimeSpan.FromMilliseconds(380) };
    private readonly DispatcherTimer _noticeTimer = new() { Interval = TimeSpan.FromSeconds(4) };
    private readonly DispatcherTimer _copyTimer = new() { Interval = TimeSpan.FromSeconds(2) };

    private NetSendService? _service;
    private bool _active;
    private bool _ticking;
    private string _mode = "file";
    private string _pickedPath = string.Empty;
    private string _pickedName = string.Empty;
    private string _selectedTarget = string.Empty;
    private string _lastPeersKey = string.Empty;
    private string _offerId = string.Empty;
    private string _lastTransferKey = string.Empty;

    private ProgressBar? _outProgress;
    private TextBlock? _outProgressText;
    private ProgressBar? _inProgress;
    private TextBlock? _inProgressText;

    public NetSendView()
    {
        InitializeComponent();
        _timer.Tick += async (_, _) => await TickAsync();
        _noticeTimer.Tick += (_, _) =>
        {
            _noticeTimer.Stop();
            NoticeText.Visibility = Visibility.Collapsed;
        };
        _copyTimer.Tick += (_, _) =>
        {
            _copyTimer.Stop();
            if (NoticeText.Text == Localization.T("Copied to clipboard"))
            {
                NoticeText.Visibility = Visibility.Collapsed;
            }
        };
        ModeFileButton.Click += (_, _) => SetMode("file");
        ModeTextButton.Click += (_, _) => SetMode("text");
        RefreshTexts();
        SetMode("file");
    }

    /// <summary>Wires the shared NetSend/BreachWatch daemon service.</summary>
    public void Attach(NetSendService service)
    {
        _service = service;
    }

    /// <summary>Re-applies localized labels after a language change.</summary>
    public void RefreshTexts()
    {
        HeaderTitle.Text = "NetSend";
        HeaderSubtitle.Text = Localization.T("Send files, text and links over your local network");
        ScanButton.Content = Localization.T("Scan");
        StatusLabel.Text = Localization.T("Ready");
        ThisDeviceTitle.Text = Localization.T("THIS DEVICE");
        NearbyTitle.Text = Localization.T("NEARBY DEVICES");
        EmptyPeersTitle.Text = Localization.T("No devices found yet");
        EmptyPeersHint.Text = Localization.T("Connect both devices to the same Wi-Fi, or type a direct IP such as 192.168.0.10 below. Works over WireGuard VPN too.");
        DirectTitle.Text = Localization.T("DIRECT IP");
        ModeFileButton.Content = Localization.T("File");
        ModeTextButton.Content = Localization.T("Text · Link");
        PickFileButton.Content = Localization.T("Choose a file");
        SendFileButton.Content = Localization.T("Send file");
        SendTextButton.Content = Localization.T("Send text");
        OfferKicker.Text = Localization.T("SECURITY CODE");
        OfferTitle.Text = Localization.T("Incoming file");
        OfferPinLabel.Text = Localization.T("Security code");
        OfferMatchHint.Text = Localization.T("Check that the other device shows this same 6-digit code.");
        OfferNote.Text = Localization.T("Nothing is received until you accept.");
        OfferAcceptButton.Content = Localization.T("Accept");
        OfferRejectButton.Content = Localization.T("Reject");
        TargetBox.ToolTip = "192.168.0.10";
        _lastPeersKey = string.Empty;
        _lastTransferKey = string.Empty;
    }

    public void OnShown()
    {
        _active = true;
        _ = EnsureServiceAsync();
        _timer.Start();
        _ = TickAsync();
    }

    public void OnHidden()
    {
        _active = false;
        _timer.Stop();
    }

    private async Task EnsureServiceAsync()
    {
        if (_service == null)
        {
            return;
        }
        try
        {
            await _service.EnsureStartedAsync();
        }
        catch
        {
            // The status tick reports the offline state.
        }
    }

    private void ShowNotice(string message, bool error = true)
    {
        NoticeText.Text = message;
        NoticeText.SetResourceReference(TextBlock.ForegroundProperty, error ? "ErrorBrush" : "SuccessBrush");
        NoticeText.Visibility = Visibility.Visible;
        _noticeTimer.Stop();
        _noticeTimer.Start();
    }

    // ------------------------------------------------------------------
    // Mode / file picking
    // ------------------------------------------------------------------

    private void SetMode(string mode)
    {
        _mode = mode;
        FileSection.Visibility = mode == "file" ? Visibility.Visible : Visibility.Collapsed;
        TextSection.Visibility = mode == "text" ? Visibility.Visible : Visibility.Collapsed;
        StyleModeButton(ModeFileButton, mode == "file");
        StyleModeButton(ModeTextButton, mode == "text");
    }

    private static void StyleModeButton(Button button, bool selected)
    {
        button.SetResourceReference(Control.BackgroundProperty, selected ? "ModeSelectedBrush" : "SecondaryBgBrush");
        button.SetResourceReference(Control.BorderBrushProperty, selected ? "MintBrush" : "SecondaryBorderBrush");
    }

    private void ModeFileButton_Click(object sender, RoutedEventArgs e) => SetMode("file");

    private void ModeTextButton_Click(object sender, RoutedEventArgs e) => SetMode("text");

    private void PickFileButton_Click(object sender, RoutedEventArgs e)
    {
        var dialog = new Microsoft.Win32.OpenFileDialog
        {
            Title = Localization.T("Choose a file"),
            CheckFileExists = true,
            Multiselect = false,
        };
        bool? result = dialog.ShowDialog(Window.GetWindow(this));
        if (result == true)
        {
            _pickedPath = dialog.FileName;
            _pickedName = Path.GetFileName(dialog.FileName);
            PickedFileText.Text = _pickedName;
        }
    }

    private string CurrentTarget()
    {
        string typed = TargetBox.Text?.Trim() ?? string.Empty;
        return typed.Length > 0 ? typed : _selectedTarget;
    }

    private async void SendFileButton_Click(object sender, RoutedEventArgs e)
    {
        if (_service == null)
        {
            return;
        }
        string target = CurrentTarget();
        if (target.Length == 0)
        {
            ShowNotice(Localization.T("Select a device or type a direct IP first."));
            return;
        }
        if (_pickedPath.Length == 0 || !File.Exists(_pickedPath))
        {
            ShowNotice(Localization.T("Choose a file to send first."));
            return;
        }
        await EnsureServiceAsync();
        string? raw = await _service.SendFileAsync(target, _pickedPath);
        string? error = ParseActionError(raw);
        if (error != null)
        {
            ShowNotice(error);
        }
        _lastTransferKey = string.Empty;
        await TickAsync();
    }

    private async void SendTextButton_Click(object sender, RoutedEventArgs e)
    {
        if (_service == null)
        {
            return;
        }
        string target = CurrentTarget();
        if (target.Length == 0)
        {
            ShowNotice(Localization.T("Select a device or type a direct IP first."));
            return;
        }
        string text = TextInput.Text ?? string.Empty;
        if (text.Trim().Length == 0)
        {
            ShowNotice(Localization.T("Type something to send first."));
            return;
        }
        await EnsureServiceAsync();
        string? raw = await _service.SendTextAsync(target, text);
        string? error = ParseActionError(raw);
        if (error != null)
        {
            ShowNotice(error);
        }
        _lastTransferKey = string.Empty;
        await TickAsync();
    }

    private static string? ParseActionError(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return null;
        }
        try
        {
            using System.Text.Json.JsonDocument doc = System.Text.Json.JsonDocument.Parse(raw);
            if (doc.RootElement.TryGetProperty("ok", out System.Text.Json.JsonElement ok) && ok.GetBoolean())
            {
                return null;
            }
            if (doc.RootElement.TryGetProperty("error", out System.Text.Json.JsonElement err))
            {
                return err.GetString();
            }
        }
        catch
        {
            // Ignore malformed responses.
        }
        return null;
    }

    private async void ScanButton_Click(object sender, RoutedEventArgs e)
    {
        if (_service == null)
        {
            return;
        }
        await EnsureServiceAsync();
        await _service.RefreshAsync();
        _lastPeersKey = string.Empty;
        await TickAsync();
    }

    // ------------------------------------------------------------------
    // Polling + rendering
    // ------------------------------------------------------------------

    private async Task TickAsync()
    {
        if (!_active || _ticking || _service == null)
        {
            return;
        }
        _ticking = true;
        try
        {
            NetSendStatus? status = await _service.GetStatusAsync();
            if (!_active)
            {
                return;
            }
            ApplyStatus(status);
        }
        catch
        {
            ApplyStatus(null);
        }
        finally
        {
            _ticking = false;
        }
    }

    private void ApplyStatus(NetSendStatus? status)
    {
        bool running = status?.Running == true;
        StatusLabel.Text = running ? Localization.T("Ready") : Localization.T("Connecting…");
        StatusDot.SetResourceReference(Shape.FillProperty, running ? "MintBrush" : "ToggleTrackOffBrush");

        if (status == null)
        {
            DeviceNameText.Text = Environment.MachineName;
            RenderPeers(new List<NetSendPeer>());
            RenderTransfers(null);
            HideOffer();
            return;
        }

        DeviceNameText.Text = string.IsNullOrWhiteSpace(status.DeviceName) ? Environment.MachineName : status.DeviceName;
        RenderAddresses(status.Addresses ?? new List<string>());
        RenderPeers(status.Peers ?? new List<NetSendPeer>());
        RenderTransfers(status);
        UpdateOffer(status);
    }

    private void RenderAddresses(List<string> addresses)
    {
        AddressPanel.Children.Clear();
        if (addresses.Count == 0)
        {
            var none = new TextBlock
            {
                Text = Localization.T("No network address"),
                FontSize = 12.5,
                Margin = new Thickness(0, 0, 0, 0),
            };
            none.SetResourceReference(TextBlock.ForegroundProperty, "MutedBrush");
            AddressPanel.Children.Add(none);
            return;
        }
        foreach (string address in addresses.Take(3))
        {
            var chip = new Button
            {
                Content = address,
                Style = TryFindResource("SecondaryButtonStyle") as Style,
                FontSize = 12.5,
                Padding = new Thickness(10, 4, 10, 4),
                Margin = new Thickness(0, 0, 6, 4),
                ToolTip = Localization.T("Copy"),
            };
            string value = address;
            chip.Click += (_, _) => CopyToClipboard(value);
            AddressPanel.Children.Add(chip);
        }
    }

    private void RenderPeers(List<NetSendPeer> peers)
    {
        var valid = peers.Where(p => !string.IsNullOrWhiteSpace(p.Ip) && p.Port > 0 && p.Port <= 65535).ToList();
        string key = string.Join("|", valid.Select(p => p.Name + "," + p.Os + "," + p.Ip + "," + p.Port)) + "|" + _selectedTarget;
        if (key == _lastPeersKey)
        {
            return;
        }
        _lastPeersKey = key;
        PeersPanel.Children.Clear();
        EmptyPeersPanel.Visibility = valid.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        foreach (NetSendPeer peer in valid)
        {
            PeersPanel.Children.Add(BuildPeerRow(peer));
        }
    }

    private Border BuildPeerRow(NetSendPeer peer)
    {
        string target = peer.Ip + ":" + peer.Port;
        bool selected = string.Equals(target, _selectedTarget, StringComparison.Ordinal);
        var row = new Border
        {
            CornerRadius = new CornerRadius(14),
            BorderThickness = new Thickness(1),
            Padding = new Thickness(12, 10, 12, 10),
            Margin = new Thickness(0, 6, 0, 0),
            Cursor = Cursors.Hand,
        };
        row.SetResourceReference(Border.BackgroundProperty, selected ? "ModeSelectedBrush" : "SecondaryBgBrush");
        row.SetResourceReference(Border.BorderBrushProperty, selected ? "MintBrush" : "SecondaryBorderBrush");

        var grid = new Grid();
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

        var icon = new Border
        {
            Width = 38,
            Height = 38,
            CornerRadius = new CornerRadius(12),
            Child = new TextBlock
            {
                Text = OsIcon(peer.Os),
                FontSize = 15,
                FontWeight = FontWeights.Bold,
                HorizontalAlignment = HorizontalAlignment.Center,
                VerticalAlignment = VerticalAlignment.Center,
            },
        };
        icon.SetResourceReference(Border.BackgroundProperty, "MintNoteBrush");
        grid.Children.Add(icon);

        var texts = new StackPanel { Margin = new Thickness(10, 0, 8, 0), VerticalAlignment = VerticalAlignment.Center };
        var name = new TextBlock { Text = peer.Name, FontSize = 15, FontWeight = FontWeights.Bold, TextTrimming = TextTrimming.CharacterEllipsis };
        name.SetResourceReference(TextBlock.ForegroundProperty, "NavyInkBrush");
        texts.Children.Add(name);
        var detail = new TextBlock { Text = peer.Ip + " · " + OsLabel(peer.Os), FontSize = 12 };
        detail.SetResourceReference(TextBlock.ForegroundProperty, "MutedBrush");
        texts.Children.Add(detail);
        Grid.SetColumn(texts, 1);
        grid.Children.Add(texts);

        var badge = new Border
        {
            CornerRadius = new CornerRadius(999),
            Padding = new Thickness(9, 4, 9, 4),
            VerticalAlignment = VerticalAlignment.Center,
            Child = new TextBlock
            {
                Text = Localization.T("LAN"),
                FontSize = 11,
                FontWeight = FontWeights.Bold,
            },
        };
        badge.SetResourceReference(Border.BackgroundProperty, "InputBgBrush");
        badge.SetResourceReference(Border.BorderBrushProperty, "SecondaryBorderBrush");
        badge.BorderThickness = new Thickness(1);
        Grid.SetColumn(badge, 2);
        grid.Children.Add(badge);

        row.Child = grid;
        row.MouseLeftButtonUp += (_, _) =>
        {
            _selectedTarget = target;
            TargetBox.Text = target;
            _lastPeersKey = string.Empty;
            if (_service != null)
            {
                _ = RefreshPeersSoonAsync();
            }
        };
        return row;
    }

    private async Task RefreshPeersSoonAsync()
    {
        if (_service == null)
        {
            return;
        }
        NetSendStatus? status = await _service.GetStatusAsync();
        if (status?.Peers != null)
        {
            RenderPeers(status.Peers);
        }
    }

    private static string OsIcon(string os) => os.ToLowerInvariant() switch
    {
        "android" => "↗",
        "windows" => "▣",
        "macos" => "◈",
        _ => "▤",
    };

    private static string OsLabel(string os) => os.ToLowerInvariant() switch
    {
        "windows" => Localization.T("Windows"),
        "android" => Localization.T("Android"),
        "linux" => Localization.T("Linux"),
        "macos" => Localization.T("macOS"),
        _ => Localization.T("Device"),
    };

    // ------------------------------------------------------------------
    // Transfer cards
    // ------------------------------------------------------------------

    private void RenderTransfers(NetSendStatus? status)
    {
        NetSendOutgoingView? outgoing = status?.Outgoing;
        NetSendOfferView? incoming = status?.Incoming;
        bool showIncoming = incoming != null && incoming.State != NetSendStateText("waiting_accept");

        string signature = (outgoing == null ? "no-out" : outgoing.Id + "|" + outgoing.State + "|" + outgoing.Kind + "|" + (outgoing.Text?.Length ?? 0))
            + "#" + (showIncoming && incoming != null ? incoming.Id + "|" + incoming.State + "|" + incoming.Kind + "|" + (incoming.SavedPath ?? "") : "no-in");
        if (signature != _lastTransferKey)
        {
            _lastTransferKey = signature;
            _outProgress = null;
            _outProgressText = null;
            _inProgress = null;
            _inProgressText = null;
            TransferPanel.Children.Clear();
            if (outgoing != null)
            {
                TransferPanel.Children.Add(BuildOutgoingCard(outgoing));
            }
            if (showIncoming && incoming != null)
            {
                TransferPanel.Children.Add(BuildIncomingCard(incoming));
            }
        }
        if (outgoing != null && _outProgress != null)
        {
            _outProgress.Value = Math.Clamp(outgoing.Percent, 0, 100);
            if (_outProgressText != null)
            {
                _outProgressText.Text = FormatPercentSpeed(outgoing.Percent, outgoing.SpeedBps);
            }
        }
        if (incoming != null && _inProgress != null)
        {
            _inProgress.Value = Math.Clamp(incoming.Percent, 0, 100);
            if (_inProgressText != null)
            {
                _inProgressText.Text = FormatPercentSpeed(incoming.Percent, incoming.SpeedBps);
            }
        }
    }

    private static string NetSendStateText(string state) => state;

    private Border MakeCard()
    {
        var card = new Border
        {
            CornerRadius = new CornerRadius(22),
            BorderThickness = new Thickness(1),
            Padding = new Thickness(16, 14, 16, 14),
            Margin = new Thickness(0, 12, 0, 0),
        };
        card.SetResourceReference(Border.BackgroundProperty, "CardBrush");
        card.SetResourceReference(Border.BorderBrushProperty, "CardBorderBrush");
        return card;
    }

    private TextBlock CardLabel(string text, double size, string brushKey, bool bold = false)
    {
        var block = new TextBlock
        {
            Text = text,
            FontSize = size,
            FontWeight = bold ? FontWeights.Bold : FontWeights.Normal,
            TextWrapping = TextWrapping.Wrap,
        };
        block.SetResourceReference(TextBlock.ForegroundProperty, brushKey);
        return block;
    }

    private FrameworkElement BuildPinBlock(string pin)
    {
        string formatted = pin.Length == 6 ? pin[..3] + " " + pin[3..] : pin;
        var stack = new StackPanel { Margin = new Thickness(0, 8, 0, 0) };
        stack.Children.Add(CardLabel(Localization.T("Security code"), 11, "SlateBrush", true));
        var pinBorder = new Border
        {
            CornerRadius = new CornerRadius(16),
            Padding = new Thickness(10, 6, 10, 6),
            Margin = new Thickness(0, 5, 0, 0),
            Child = new TextBlock
            {
                Text = formatted,
                FontFamily = new FontFamily("Consolas"),
                FontSize = 34,
                FontWeight = FontWeights.Bold,
                HorizontalAlignment = HorizontalAlignment.Center,
            },
        };
        pinBorder.SetResourceReference(Border.BackgroundProperty, "MintNoteBrush");
        ((TextBlock)pinBorder.Child).SetResourceReference(TextBlock.ForegroundProperty, "NavyInkBrush");
        stack.Children.Add(pinBorder);
        return stack;
    }

    private FrameworkElement BuildProgressBlock()
    {
        var stack = new StackPanel { Margin = new Thickness(0, 10, 0, 0) };
        var bar = new ProgressBar { Minimum = 0, Maximum = 100, Height = 10 };
        stack.Children.Add(bar);
        var text = new TextBlock { FontSize = 12.5, FontWeight = FontWeights.SemiBold, Margin = new Thickness(0, 6, 0, 0) };
        text.SetResourceReference(TextBlock.ForegroundProperty, "MutedBrush");
        stack.Children.Add(text);
        return stack;
    }

    private Button MakeSecondaryAction(string label, RoutedEventHandler onClick, bool danger = false)
    {
        var button = new Button
        {
            Content = label,
            Style = TryFindResource("SecondaryButtonStyle") as Style,
            MinHeight = 42,
            Margin = new Thickness(0, 10, 0, 0),
        };
        if (danger)
        {
            button.SetResourceReference(Control.ForegroundProperty, "ErrorBrush");
        }
        button.Click += onClick;
        return button;
    }

    private Border BuildOutgoingCard(NetSendOutgoingView outgoing)
    {
        Border card = MakeCard();
        var stack = new StackPanel();
        card.Child = stack;
        stack.Children.Add(CardLabel(Localization.T(outgoing.Kind == "text" ? "Text · Link" : "File"), 11, "SlateBrush", true));
        string title = outgoing.Kind == "text" ? Localization.T("Text · Link") : outgoing.FileName;
        var titleBlock = CardLabel(title, 15.5, "NavyInkBrush", true);
        titleBlock.Margin = new Thickness(0, 3, 0, 0);
        titleBlock.TextTrimming = TextTrimming.CharacterEllipsis;
        stack.Children.Add(titleBlock);
        var peer = CardLabel(outgoing.PeerName, 12.5, "MutedBrush");
        peer.Margin = new Thickness(0, 2, 0, 0);
        stack.Children.Add(peer);

        switch (outgoing.State)
        {
            case "waiting_accept":
                stack.Children.Add(BuildPinBlock(outgoing.Pin));
                var hint = CardLabel(Localization.T("The other device must show this same code."), 12.5, "MutedBrush");
                hint.Margin = new Thickness(0, 4, 0, 0);
                stack.Children.Add(hint);
                var waiting = CardLabel(Localization.T("Waiting for the other device…"), 13, "NavyInkBrush", true);
                waiting.Margin = new Thickness(0, 8, 0, 0);
                stack.Children.Add(waiting);
                stack.Children.Add(MakeSecondaryAction(Localization.T("Cancel"), async (_, _) =>
                {
                    if (_service != null) await _service.CancelAsync();
                }));
                break;
            case "preparing":
            case "connecting":
                var prep = CardLabel(Localization.T(outgoing.State == "preparing" ? "Preparing…" : "Connecting…"), 13, "MutedBrush");
                prep.Margin = new Thickness(0, 8, 0, 0);
                stack.Children.Add(prep);
                stack.Children.Add(MakeSecondaryAction(Localization.T("Cancel"), async (_, _) =>
                {
                    if (_service != null) await _service.CancelAsync();
                }));
                break;
            case "transferring":
                FrameworkElement progress = BuildProgressBlock();
                stack.Children.Add(progress);
                _outProgress = progress is StackPanel sp ? sp.Children.OfType<ProgressBar>().FirstOrDefault() : null;
                _outProgressText = progress is StackPanel sp2 ? sp2.Children.OfType<TextBlock>().FirstOrDefault() : null;
                if (_outProgress != null)
                {
                    _outProgress.Value = Math.Clamp(outgoing.Percent, 0, 100);
                }
                if (_outProgressText != null)
                {
                    _outProgressText.Text = FormatPercentSpeed(outgoing.Percent, outgoing.SpeedBps);
                }
                stack.Children.Add(MakeSecondaryAction(Localization.T("Cancel"), async (_, _) =>
                {
                    if (_service != null) await _service.CancelAsync();
                }));
                break;
            case "done":
                var done = CardLabel(Localization.T("Sent"), 15, "SuccessBrush", true);
                done.Margin = new Thickness(0, 8, 0, 0);
                stack.Children.Add(done);
                stack.Children.Add(MakeSecondaryAction(Localization.T("Dismiss"), async (_, _) =>
                {
                    if (_service != null) await _service.ClearFinishedAsync();
                }));
                break;
            default:
                string message = string.IsNullOrWhiteSpace(outgoing.Error)
                    ? Localization.T(outgoing.State == "rejected" ? "Declined on the other device" : outgoing.State == "timeout" ? "Timed out — nothing was transferred" : outgoing.State == "cancelled" ? "Cancelled" : "Transfer failed")
                    : outgoing.Error!;
                var error = CardLabel(message, 13, "ErrorBrush", true);
                error.Margin = new Thickness(0, 8, 0, 0);
                stack.Children.Add(error);
                stack.Children.Add(MakeSecondaryAction(Localization.T("Dismiss"), async (_, _) =>
                {
                    if (_service != null) await _service.ClearFinishedAsync();
                }));
                break;
        }
        return card;
    }

    private Border BuildIncomingCard(NetSendOfferView incoming)
    {
        Border card = MakeCard();
        var stack = new StackPanel();
        card.Child = stack;
        stack.Children.Add(CardLabel(Localization.T(incoming.Kind == "text" ? "Incoming text" : "Incoming file"), 11, "SlateBrush", true));
        var from = CardLabel(incoming.FromName, 15.5, "NavyInkBrush", true);
        from.Margin = new Thickness(0, 3, 0, 0);
        stack.Children.Add(from);
        if (incoming.Kind != "text" && !string.IsNullOrWhiteSpace(incoming.FileName))
        {
            var file = CardLabel(incoming.FileName + " · " + FormatSize(incoming.Size), 13.5, "NavyInkBrush");
            file.Margin = new Thickness(0, 2, 0, 0);
            stack.Children.Add(file);
        }
        switch (incoming.State)
        {
            case "receiving":
                FrameworkElement progress = BuildProgressBlock();
                stack.Children.Add(progress);
                _inProgress = progress is StackPanel sp ? sp.Children.OfType<ProgressBar>().FirstOrDefault() : null;
                _inProgressText = progress is StackPanel sp2 ? sp2.Children.OfType<TextBlock>().FirstOrDefault() : null;
                if (_inProgress != null)
                {
                    _inProgress.Value = Math.Clamp(incoming.Percent, 0, 100);
                }
                if (_inProgressText != null)
                {
                    _inProgressText.Text = FormatPercentSpeed(incoming.Percent, incoming.SpeedBps);
                }
                stack.Children.Add(MakeSecondaryAction(Localization.T("Cancel"), async (_, _) =>
                {
                    if (_service != null) await _service.CancelAsync();
                }));
                break;
            case "done":
                if (incoming.Kind == "text")
                {
                    var text = new TextBox
                    {
                        Text = incoming.Text ?? string.Empty,
                        IsReadOnly = true,
                        TextWrapping = TextWrapping.Wrap,
                        BorderThickness = new Thickness(0),
                        Background = Brushes.Transparent,
                        FontSize = 14,
                        Margin = new Thickness(0, 8, 0, 0),
                    };
                    text.SetResourceReference(TextBox.ForegroundProperty, "NavyInkBrush");
                    stack.Children.Add(text);
                    var row = new StackPanel { Orientation = Orientation.Horizontal, Margin = new Thickness(0, 8, 0, 0) };
                    var copy = new Button
                    {
                        Content = Localization.T("Copy"),
                        Style = TryFindResource("SecondaryButtonStyle") as Style,
                        Padding = new Thickness(14, 8, 14, 8),
                        Margin = new Thickness(0, 0, 8, 0),
                    };
                    string value = incoming.Text ?? string.Empty;
                    copy.Click += (_, _) => CopyToClipboard(value);
                    row.Children.Add(copy);
                    string safeUrl = incoming.SafeUrl ?? string.Empty;
                    if (safeUrl.StartsWith("http://", StringComparison.OrdinalIgnoreCase) || safeUrl.StartsWith("https://", StringComparison.OrdinalIgnoreCase))
                    {
                        var open = new Button
                        {
                            Content = Localization.T("Open link"),
                            Style = TryFindResource("PrimaryButtonStyle") as Style,
                            Padding = new Thickness(14, 8, 14, 8),
                        };
                        string url = safeUrl;
                        open.Click += (_, _) => OpenUrl(url);
                        row.Children.Add(open);
                    }
                    stack.Children.Add(row);
                }
                else
                {
                    var saved = CardLabel(Localization.T("Received"), 15, "SuccessBrush", true);
                    saved.Margin = new Thickness(0, 8, 0, 0);
                    stack.Children.Add(saved);
                    if (!string.IsNullOrWhiteSpace(incoming.SavedPath))
                    {
                        var path = CardLabel(Localization.F("Saved to {0}", incoming.SavedPath!), 12, "MutedBrush");
                        path.Margin = new Thickness(0, 3, 0, 0);
                        stack.Children.Add(path);
                    }
                }
                stack.Children.Add(MakeSecondaryAction(Localization.T("Dismiss"), async (_, _) =>
                {
                    if (_service != null) await _service.ClearFinishedAsync();
                }));
                break;
            case "error":
                var err = CardLabel(string.IsNullOrWhiteSpace(incoming.Error) ? Localization.T("Transfer failed") : incoming.Error!, 13, "ErrorBrush", true);
                err.Margin = new Thickness(0, 8, 0, 0);
                stack.Children.Add(err);
                stack.Children.Add(MakeSecondaryAction(Localization.T("Dismiss"), async (_, _) =>
                {
                    if (_service != null) await _service.ClearFinishedAsync();
                }));
                break;
            default:
                var stateText = CardLabel(Localization.T(incoming.State == "rejected" ? "Declined" : "Cancelled"), 13, "MutedBrush", true);
                stateText.Margin = new Thickness(0, 8, 0, 0);
                stack.Children.Add(stateText);
                break;
        }
        return card;
    }

    private static string FormatPercentSpeed(double percent, long speedBps)
    {
        double clamped = Math.Clamp(percent, 0, 100);
        string speed;
        if (speedBps < 1024)
        {
            speed = speedBps + " B/s";
        }
        else if (speedBps < 1024 * 1024)
        {
            speed = (speedBps / 1024.0).ToString("0", CultureInfo.InvariantCulture) + " KB/s";
        }
        else
        {
            speed = (speedBps / (1024.0 * 1024.0)).ToString("0.0", CultureInfo.InvariantCulture) + " MB/s";
        }
        return ((int)clamped) + "%  ·  " + speed;
    }

    private static string FormatSize(long bytes)
    {
        if (bytes < 1024) return bytes + " B";
        double kb = bytes / 1024.0;
        if (kb < 1024) return kb.ToString("0.0", CultureInfo.InvariantCulture) + " KB";
        double mb = kb / 1024.0;
        if (mb < 1024) return mb.ToString("0.0", CultureInfo.InvariantCulture) + " MB";
        return (mb / 1024.0).ToString("0.00", CultureInfo.InvariantCulture) + " GB";
    }

    private void CopyToClipboard(string text)
    {
        try
        {
            Clipboard.SetText(text);
            NoticeText.Text = Localization.T("Copied to clipboard");
            NoticeText.SetResourceReference(TextBlock.ForegroundProperty, "SuccessBrush");
            NoticeText.Visibility = Visibility.Visible;
            _copyTimer.Stop();
            _copyTimer.Start();
        }
        catch
        {
            // Clipboard can be busy; ignore.
        }
    }

    private static void OpenUrl(string url)
    {
        if (!(url.StartsWith("http://", StringComparison.OrdinalIgnoreCase) || url.StartsWith("https://", StringComparison.OrdinalIgnoreCase)))
        {
            return;
        }
        try
        {
            Process.Start(new ProcessStartInfo(url) { UseShellExecute = true });
        }
        catch
        {
            // Ignore.
        }
    }

    // ------------------------------------------------------------------
    // Incoming offer overlay (identical PIN on both screens)
    // ------------------------------------------------------------------

    private void UpdateOffer(NetSendStatus status)
    {
        NetSendOfferView? incoming = status.Incoming;
        if (incoming == null || incoming.State != "waiting_accept")
        {
            HideOffer();
            return;
        }
        _offerId = incoming.Id;
        bool text = incoming.Kind == "text";
        OfferTitle.Text = Localization.T(text ? "Incoming text" : "Incoming file");
        OfferFrom.Text = Localization.F("{0} wants to send", incoming.FromName);
        OfferDesc.Text = text
            ? Localization.F("Text · {0} characters", incoming.Chars)
            : incoming.FileName + " · " + FormatSize(incoming.Size);
        OfferPin.Text = incoming.Pin.Length == 6 ? incoming.Pin[..3] + " " + incoming.Pin[3..] : incoming.Pin;
        long remaining = incoming.ExpiresAt > 0
            ? Math.Max(0, (incoming.ExpiresAt - DateTimeOffset.UtcNow.ToUnixTimeMilliseconds()) / 1000)
            : status.TimeoutSec;
        OfferTimeoutHint.Text = Localization.F("Respond within {0} seconds", (int)remaining);
        OfferOverlay.Visibility = Visibility.Visible;
    }

    private void HideOffer()
    {
        _offerId = string.Empty;
        OfferOverlay.Visibility = Visibility.Collapsed;
    }

    private async void OfferAcceptButton_Click(object sender, RoutedEventArgs e)
    {
        await AnswerOfferAsync(true);
    }

    private async void OfferRejectButton_Click(object sender, RoutedEventArgs e)
    {
        await AnswerOfferAsync(false);
    }

    private async Task AnswerOfferAsync(bool accept)
    {
        if (_service == null || _offerId.Length == 0)
        {
            HideOffer();
            return;
        }
        HideOffer();
        await EnsureServiceAsync();
        await _service.RespondAsync(accept);
        _lastTransferKey = string.Empty;
        await TickAsync();
    }
}
